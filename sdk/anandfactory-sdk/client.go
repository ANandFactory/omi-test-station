// Package anandfactory provides a Go client for the AnandFactory platform API.
//
// Create a client with New, then call methods on it:
//
//	c := anandfactory.New("https://platform.anandfactory.com", "org_abc123...")
//	products, err := c.ListProducts(ctx)
//
// Configure transport behavior with builder methods:
//
//	c := anandfactory.New(url, token).
//		WithRetryPolicy(anandfactory.DefaultRetryPolicy()).
//		WithHook(anandfactory.Hook{
//			OnResponse: func(req *http.Request, resp *http.Response, d time.Duration, err error) {
//				log.Printf("%s %s → %d (%v)", req.Method, req.URL.Path, resp.StatusCode, d)
//			},
//		}).
//		WithUserAgent("omi-test-station/1.0")
package anandfactory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL is the production AnandFactory platform URL.
const DefaultBaseURL = "https://platform.anandfactory.com"

// Client is the AnandFactory platform API client. Use New to create one.
type Client struct {
	baseURL    string
	transport  *transport
	hc         *http.Client
	pollPolicy *PollPolicy
	sessions   map[string]*sessionState
	sessionMu  sync.Mutex
}

type cachedSession struct {
	Token     string
	Endpoint  string
	ExpiresAt time.Time
}

type sessionState struct {
	session    *cachedSession
	renewing   bool                // single-flight: true while a goroutine is renewing
	failKind   sessionFailKind     // why the last renewal failed
	failUntil  time.Time           // backoff: don't retry until this time
}

type sessionFailKind int

const (
	sessionOK         sessionFailKind = iota
	sessionFailTransient              // 500, timeout — retry after cooldown
	sessionFailPermanent              // 402, 403 — stop trying
)

// New creates a client for the given server URL and auth token.
// The token can be a platform admin token (pa_...), org token, or station token (st_...).
// Pass an empty baseURL to use DefaultBaseURL.
func New(baseURL, token string) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	hc := &http.Client{Timeout: 10 * time.Minute}
	t := newTransport(token, hc.Transport)
	return &Client{
		baseURL:   strings.TrimRight(baseURL, "/"),
		transport: t,
		hc:        hc,
		sessions:  make(map[string]*sessionState),
	}
}

// WithHTTPClient replaces the underlying http.Client.
// The transport's base round-tripper is updated to the new client's Transport.
func (c *Client) WithHTTPClient(hc *http.Client) *Client {
	c.hc = hc
	c.transport.base = hc.Transport
	if c.transport.base == nil {
		c.transport.base = http.DefaultTransport
	}
	return c
}

// WithTimeout sets the HTTP client timeout.
func (c *Client) WithTimeout(d time.Duration) *Client {
	c.hc.Timeout = d
	return c
}

// WithRetryPolicy sets the retry behavior. Pass nil or NoRetry() to disable retries.
func (c *Client) WithRetryPolicy(p *RetryPolicy) *Client {
	if p == nil {
		p = NoRetry()
	}
	c.transport.retry = p
	return c
}

// WithHook adds a request/response hook for logging or tracing.
// Multiple hooks are called in order of registration.
func (c *Client) WithHook(h Hook) *Client {
	c.transport.hooks = append(c.transport.hooks, h)
	return c
}

// WithUserAgent sets the User-Agent header on all requests.
func (c *Client) WithUserAgent(ua string) *Client {
	c.transport.userAgent = ua
	return c
}

// Token returns the auth token (for diagnostics; never log the full value).
func (c *Client) Token() string { return c.transport.token }

// BaseURL returns the configured server URL.
func (c *Client) BaseURL() string { return c.baseURL }

// APIError is returned for HTTP 4xx/5xx responses.
type APIError struct {
	StatusCode int
	Message    string
	Body       []byte
	RequestID  string
}

func (e *APIError) Error() string {
	prefix := ""
	if e.RequestID != "" {
		prefix = "[" + e.RequestID + "] "
	}
	if e.Message != "" {
		return fmt.Sprintf("%s%s (%d)", prefix, e.Message, e.StatusCode)
	}
	return fmt.Sprintf("%sHTTP %d: %s", prefix, e.StatusCode, string(e.Body))
}

// IsNotFound reports whether err is a 404 API error.
func IsNotFound(err error) bool {
	if e, ok := err.(*APIError); ok {
		return e.StatusCode == http.StatusNotFound
	}
	return false
}

// IsForbidden reports whether err is a 403 API error.
func IsForbidden(err error) bool {
	if e, ok := err.(*APIError); ok {
		return e.StatusCode == http.StatusForbidden
	}
	return false
}

// IsRateLimited reports whether err is a 429 API error.
func IsRateLimited(err error) bool {
	if e, ok := err.(*APIError); ok {
		return e.StatusCode == http.StatusTooManyRequests
	}
	return false
}

// IsConflict reports whether err is a 409 API error.
func IsConflict(err error) bool {
	if e, ok := err.(*APIError); ok {
		return e.StatusCode == http.StatusConflict
	}
	return false
}

// IsKeyRotated reports whether err indicates the service key was rotated.
func IsKeyRotated(err error) bool {
	if e, ok := err.(*APIError); ok {
		return e.Message == "key_rotated"
	}
	return false
}

// IsKeyExpired reports whether err indicates the service key expired.
func IsKeyExpired(err error) bool {
	if e, ok := err.(*APIError); ok {
		return e.Message == "key_expired"
	}
	return false
}

// ListOptions configures pagination for list endpoints.
type ListOptions struct {
	Limit  int
	Offset int
}

func listQuery(opts *ListOptions) string {
	if opts == nil {
		return ""
	}
	var parts []string
	if opts.Limit > 0 {
		parts = append(parts, fmt.Sprintf("limit=%d", opts.Limit))
	}
	if opts.Offset > 0 {
		parts = append(parts, fmt.Sprintf("offset=%d", opts.Offset))
	}
	if len(parts) == 0 {
		return ""
	}
	return "?" + strings.Join(parts, "&")
}

func appendListQuery(path string, opts *ListOptions) string {
	q := listQuery(opts)
	if q == "" {
		return path
	}
	if strings.Contains(path, "?") {
		return path + "&" + q[1:]
	}
	return path + q
}

func (c *Client) url(path string) string {
	return c.baseURL + "/api/v1" + path
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, contentType string) ([]byte, error) {
	return c.doWithHeaders(ctx, method, path, body, contentType, nil)
}

func (c *Client) doWithHeaders(ctx context.Context, method, path string, body io.Reader, contentType string, extraHeaders map[string]string) ([]byte, error) {
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = io.ReadAll(body)
		if err != nil {
			return nil, fmt.Errorf("read request body: %w", err)
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, c.url(path), bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	// Enable body replay on retry
	if bodyBytes != nil {
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(bodyBytes)), nil
		}
	}

	resp, err := c.transport.do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return nil, parseAPIError(resp, data)
	}

	return data, nil
}

func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	return c.do(ctx, "GET", path, nil, "")
}

func (c *Client) post(ctx context.Context, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return c.do(ctx, "POST", path, bytes.NewReader(data), "application/json")
}

func (c *Client) put(ctx context.Context, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return c.do(ctx, "PUT", path, bytes.NewReader(data), "application/json")
}

func (c *Client) putWithHeaders(ctx context.Context, path string, body any, headers map[string]string) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return c.doWithHeaders(ctx, "PUT", path, bytes.NewReader(data), "application/json", headers)
}

func (c *Client) patch(ctx context.Context, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return c.do(ctx, "PATCH", path, bytes.NewReader(data), "application/json")
}

func (c *Client) postMultipart(ctx context.Context, path, contentType string, body io.Reader) ([]byte, error) {
	return c.do(ctx, "POST", path, body, contentType)
}

func (c *Client) del(ctx context.Context, path string) error {
	_, err := c.do(ctx, "DELETE", path, nil, "")
	return err
}

func (c *Client) uploadFile(ctx context.Context, path, fieldName, filePath string, extraFields map[string]string) ([]byte, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	defer file.Close()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	for k, v := range extraFields {
		w.WriteField(k, v)
	}

	part, err := w.CreateFormFile(fieldName, filepath.Base(filePath))
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, file); err != nil {
		return nil, err
	}
	w.Close()

	return c.do(ctx, "POST", path, &buf, w.FormDataContentType())
}

func (c *Client) uploadMultipart(ctx context.Context, path string, files map[string]string, fields map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	for k, v := range fields {
		w.WriteField(k, v)
	}

	for fieldName, filePath := range files {
		file, err := os.Open(filePath)
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", filePath, err)
		}
		part, err := w.CreateFormFile(fieldName, filepath.Base(filePath))
		if err != nil {
			file.Close()
			return nil, err
		}
		io.Copy(part, file)
		file.Close()
	}
	w.Close()

	return c.do(ctx, "POST", path, &buf, w.FormDataContentType())
}

func (c *Client) downloadToFile(ctx context.Context, path, destPath string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.url(path), nil)
	if err != nil {
		return err
	}

	resp, err := c.transport.do(req)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(resp.Body)
		return parseAPIError(resp, data)
	}

	if destPath == "" {
		if cd := resp.Header.Get("Content-Disposition"); cd != "" {
			destPath = parseFilename(cd)
		}
		if destPath == "" {
			destPath = "download"
		}
	}

	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, resp.Body)
	return err
}

const (
	sessionRenewThreshold = 0.80 // start background renewal at 80% of TTL
	sessionTransientCooldown = 30 * time.Second
)

func (c *Client) ensureSession(ctx context.Context, service, programID, deviceSerial string) (*cachedSession, error) {
	key := service + ":" + programID + ":" + deviceSerial
	now := time.Now()

	c.sessionMu.Lock()
	st, exists := c.sessions[key]

	if exists {
		// Permanent failure — don't retry
		if st.failKind == sessionFailPermanent {
			c.sessionMu.Unlock()
			return nil, fmt.Errorf("session creation permanently failed for %s", key)
		}
		// Transient failure cooldown — don't spam
		if st.failKind == sessionFailTransient && now.Before(st.failUntil) {
			c.sessionMu.Unlock()
			return nil, fmt.Errorf("session creation cooling down for %s", key)
		}
		// Valid session
		if st.session != nil && now.Before(st.session.ExpiresAt.Add(-time.Minute)) {
			sess := st.session
			// Trigger background renewal when remaining TTL < 20% of 1 hour (< 12 min left)
			renewAt := st.session.ExpiresAt.Add(-time.Duration(float64(time.Hour) * (1 - sessionRenewThreshold)))
			if now.After(renewAt) && !st.renewing {
				st.renewing = true
				go c.backgroundRenew(key, service, programID, deviceSerial)
			}
			c.sessionMu.Unlock()
			return sess, nil
		}
	}

	// Need a new session — check if another goroutine is already renewing
	if exists && st.renewing && st.session != nil && now.Before(st.session.ExpiresAt) {
		// Still valid (just past the soft threshold), let background handle it
		sess := st.session
		c.sessionMu.Unlock()
		return sess, nil
	}
	c.sessionMu.Unlock()

	// Create session synchronously
	return c.createAndCacheSession(ctx, key, service, programID, deviceSerial)
}

func (c *Client) createAndCacheSession(ctx context.Context, key, service, programID, deviceSerial string) (*cachedSession, error) {
	sess, err := c.CreateServiceSession(ctx, CreateSessionRequest{
		Service:      service,
		ProgramID:    programID,
		DeviceSerial: deviceSerial,
	})
	if err != nil {
		c.sessionMu.Lock()
		if c.sessions[key] == nil {
			c.sessions[key] = &sessionState{}
		}
		st := c.sessions[key]
		st.renewing = false
		if isPermanentSessionError(err) {
			st.failKind = sessionFailPermanent
		} else {
			st.failKind = sessionFailTransient
			st.failUntil = time.Now().Add(sessionTransientCooldown)
		}
		c.sessionMu.Unlock()
		return nil, err
	}

	expiresAt, _ := time.Parse(time.RFC3339, sess.ExpiresAt)
	entry := &cachedSession{
		Token:     sess.SessionToken,
		Endpoint:  strings.TrimRight(sess.Endpoint, "/"),
		ExpiresAt: expiresAt,
	}

	c.sessionMu.Lock()
	c.sessions[key] = &sessionState{session: entry}
	c.sessionMu.Unlock()
	return entry, nil
}

func (c *Client) backgroundRenew(key, service, programID, deviceSerial string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c.createAndCacheSession(ctx, key, service, programID, deviceSerial)
}

func (c *Client) invalidateSession(token string) {
	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()
	for k, st := range c.sessions {
		if st.session != nil && st.session.Token == token {
			delete(c.sessions, k)
		}
	}
}

func isPermanentSessionError(err error) bool {
	if e, ok := err.(*APIError); ok {
		switch e.StatusCode {
		case 402, 403:
			return true
		}
		if e.Message == "limit_exceeded" || e.Message == "billing_required" {
			return true
		}
	}
	return false
}

func (c *Client) doViaEndpoint(ctx context.Context, sess *cachedSession, method, path string, body io.Reader, contentType string) ([]byte, error) {
	url := sess.Endpoint + path
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+sess.Token)
	req.Header.Set("X-Request-ID", generateRequestID())
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.transport.userAgent != "" {
		req.Header.Set("User-Agent", c.transport.userAgent)
	}

	resp, err := c.transport.base.RoundTrip(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		c.invalidateSession(sess.Token)
		return nil, parseAPIError(resp, data)
	}
	if resp.StatusCode >= 400 {
		return nil, parseAPIError(resp, data)
	}
	return data, nil
}

func (c *Client) getViaEndpoint(ctx context.Context, sess *cachedSession, path string) ([]byte, error) {
	return c.doViaEndpoint(ctx, sess, "GET", path, nil, "")
}

func (c *Client) postViaEndpoint(ctx context.Context, sess *cachedSession, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return c.doViaEndpoint(ctx, sess, "POST", path, bytes.NewReader(data), "application/json")
}

func (c *Client) deleteViaEndpoint(ctx context.Context, sess *cachedSession, path string) error {
	_, err := c.doViaEndpoint(ctx, sess, "DELETE", path, nil, "")
	return err
}

func (c *Client) uploadViaEndpoint(ctx context.Context, sess *cachedSession, path, fieldName, filePath string, extraFields map[string]string) ([]byte, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	defer file.Close()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range extraFields {
		w.WriteField(k, v)
	}
	part, err := w.CreateFormFile(fieldName, filepath.Base(filePath))
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, file); err != nil {
		return nil, err
	}
	w.Close()

	return c.doViaEndpoint(ctx, sess, "POST", path, &buf, w.FormDataContentType())
}

// sessionDo runs fn with a session. On 401, invalidates the session, gets a new one, and retries once.
func (c *Client) sessionDo(ctx context.Context, service, programID, deviceSerial string, fn func(*cachedSession) ([]byte, error)) ([]byte, error) {
	sess, err := c.ensureSession(ctx, service, programID, deviceSerial)
	if err != nil {
		return nil, err
	}
	data, err := fn(sess)
	if err != nil && isAuthError(err) {
		c.invalidateSession(sess.Token)
		sess2, err2 := c.ensureSession(ctx, service, programID, deviceSerial)
		if err2 != nil {
			return nil, err // return original error
		}
		return fn(sess2)
	}
	return data, err
}

func parseAPIError(resp *http.Response, data []byte) *APIError {
	apiErr := &APIError{
		StatusCode: resp.StatusCode,
		Body:       data,
		RequestID:  resp.Request.Header.Get("X-Request-ID"),
	}
	var errResp struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &errResp) == nil && errResp.Error != "" {
		apiErr.Message = errResp.Error
	}
	return apiErr
}

func parseFilename(cd string) string {
	for _, part := range strings.Split(cd, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "filename=") {
			fn := strings.TrimPrefix(part, "filename=")
			fn = strings.Trim(fn, `"`)
			if fn != "" {
				return fn
			}
		}
	}
	return ""
}

func decode[T any](data []byte) (*T, error) {
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return &v, nil
}

func decodeList[T any](data []byte) ([]T, error) {
	var v []T
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return v, nil
}
