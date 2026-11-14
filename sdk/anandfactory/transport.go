package anandfactory

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"math"
	mrand "math/rand"
	"net/http"
	"strconv"
	"time"
)

// RetryPolicy configures automatic retry for transient failures.
type RetryPolicy struct {
	MaxAttempts     int
	InitialDelay    time.Duration
	MaxDelay        time.Duration
	Multiplier      float64
	Jitter          bool
	RetryableStatus func(statusCode int) bool
}

// DefaultRetryPolicy returns a production-ready retry configuration:
// 3 attempts, exponential backoff starting at 500ms (×2 with jitter),
// capped at 30s, retries on 429 and 5xx.
func DefaultRetryPolicy() *RetryPolicy {
	return &RetryPolicy{
		MaxAttempts:  3,
		InitialDelay: 500 * time.Millisecond,
		MaxDelay:     30 * time.Second,
		Multiplier:   2.0,
		Jitter:       true,
		RetryableStatus: func(code int) bool {
			return code == http.StatusTooManyRequests || code >= 500
		},
	}
}

// NoRetry returns a policy that never retries.
func NoRetry() *RetryPolicy {
	return &RetryPolicy{MaxAttempts: 1}
}

// Hook provides optional visibility into request/response lifecycle.
// Set either or both callbacks; nil callbacks are skipped.
type Hook struct {
	OnRequest  func(req *http.Request)
	OnResponse func(req *http.Request, resp *http.Response, duration time.Duration, err error)
}

type transport struct {
	base      http.RoundTripper
	token     string
	retry     *RetryPolicy
	hooks     []Hook
	userAgent string
}

func newTransport(token string, base http.RoundTripper) *transport {
	if base == nil {
		base = http.DefaultTransport
	}
	return &transport{
		base:  base,
		token: token,
		retry: DefaultRetryPolicy(),
	}
}

// do executes a request through the full middleware chain: build request →
// inject auth + request ID → pre-hook → round-trip → post-hook → retry decision.
//
// newReq is called before each attempt so the body is always fresh — this avoids
// the body-consumed-on-retry bug that plagues single-request retry loops.
func (t *transport) do(req *http.Request) (*http.Response, error) {
	t.applyHeaders(req)

	policy := t.retry
	if policy == nil || policy.MaxAttempts < 1 {
		policy = &RetryPolicy{MaxAttempts: 1}
	}

	var lastErr error
	for attempt := 0; attempt < policy.MaxAttempts; attempt++ {
		if attempt > 0 {
			delay := t.backoff(policy, attempt, nil)
			select {
			case <-req.Context().Done():
				return nil, req.Context().Err()
			case <-time.After(delay):
			}

			// Rebuild request with fresh body for retry
			if req.GetBody != nil {
				body, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				req.Body = body
			}
		}

		start := time.Now()
		for i := range t.hooks {
			if t.hooks[i].OnRequest != nil {
				t.hooks[i].OnRequest(req)
			}
		}

		resp, err := t.base.RoundTrip(req)
		elapsed := time.Since(start)

		for i := range t.hooks {
			if t.hooks[i].OnResponse != nil {
				t.hooks[i].OnResponse(req, resp, elapsed, err)
			}
		}

		if err != nil {
			lastErr = err
			if attempt < policy.MaxAttempts-1 {
				continue
			}
			return nil, lastErr
		}

		isLast := attempt >= policy.MaxAttempts-1
		shouldRetry := !isLast && policy.RetryableStatus != nil && policy.RetryableStatus(resp.StatusCode)

		if shouldRetry {
			// Respect Retry-After header from 429 responses
			if resp.StatusCode == http.StatusTooManyRequests {
				if ra := resp.Header.Get("Retry-After"); ra != "" {
					if secs, err := strconv.Atoi(ra); err == nil && secs > 0 {
						delay := time.Duration(secs) * time.Second
						if delay > policy.MaxDelay {
							delay = policy.MaxDelay
						}
						io.Copy(io.Discard, resp.Body)
						resp.Body.Close()
						select {
						case <-req.Context().Done():
							return nil, req.Context().Err()
						case <-time.After(delay):
						}
						continue
					}
				}
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			continue
		}

		return resp, nil
	}
	return nil, lastErr
}

func (t *transport) applyHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+t.token)
	if req.Header.Get("X-Request-ID") == "" {
		req.Header.Set("X-Request-ID", generateRequestID())
	}
	if t.userAgent != "" {
		req.Header.Set("User-Agent", t.userAgent)
	}
}

func (t *transport) backoff(policy *RetryPolicy, attempt int, resp *http.Response) time.Duration {
	delay := float64(policy.InitialDelay) * math.Pow(policy.Multiplier, float64(attempt-1))
	if delay > float64(policy.MaxDelay) {
		delay = float64(policy.MaxDelay)
	}
	if policy.Jitter {
		delay = delay * (0.5 + mrand.Float64()*0.5)
	}
	return time.Duration(delay)
}

func generateRequestID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
