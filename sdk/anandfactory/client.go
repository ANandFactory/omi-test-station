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
	"time"
)

// DefaultBaseURL is the production AnandFactory platform URL.
const DefaultBaseURL = "https://platform.anandfactory.com"

// Client is the AnandFactory platform API client. Use New to create one.
type Client struct {
	baseURL   string
	transport *transport
	hc        *http.Client
}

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

func (c *Client) url(path string) string {
	return c.baseURL + "/api/v1" + path
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, contentType string) ([]byte, error) {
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

func (c *Client) patch(ctx context.Context, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return c.do(ctx, "PATCH", path, bytes.NewReader(data), "application/json")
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
