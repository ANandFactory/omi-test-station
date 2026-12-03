package station

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"time"
)

const (
	defaultMaxRetries = 3
	defaultBaseDelay  = 1 * time.Second
	maxBackoffDelay   = 30 * time.Second
)

// httpDoWithRetry sends an HTTP request with exponential backoff on transient failures.
// Retries on network errors and 5xx server errors. Returns immediately on 2xx/3xx/4xx.
func HttpDoWithRetry(method, url string, body []byte, headers map[string]string, timeout time.Duration) (*http.Response, error) {
	var lastErr error

	for attempt := 0; attempt <= defaultMaxRetries; attempt++ {
		if attempt > 0 {
			delay := backoffDelay(attempt)
			fmt.Printf("  Retry %d/%d in %v...\n", attempt, defaultMaxRetries, delay.Round(time.Millisecond))
			time.Sleep(delay)
		}

		client := &http.Client{Timeout: timeout}
		var bodyReader io.Reader
		if body != nil {
			bodyReader = bytes.NewReader(body)
		}

		req, err := http.NewRequest(method, url, bodyReader)
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			fmt.Printf("  Request failed: %v\n", err)
			continue
		}

		if resp.StatusCode >= 500 {
			respBody, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			lastErr = fmt.Errorf("server %d: %s", resp.StatusCode, string(respBody))
			fmt.Printf("  Server error %d -- will retry\n", resp.StatusCode)
			continue
		}

		return resp, nil
	}

	return nil, fmt.Errorf("failed after %d attempts: %w", defaultMaxRetries+1, lastErr)
}

func backoffDelay(attempt int) time.Duration {
	base := float64(defaultBaseDelay)
	delay := base * math.Pow(2, float64(attempt-1))
	if delay > float64(maxBackoffDelay) {
		delay = float64(maxBackoffDelay)
	}
	jitter := delay * 0.25 * (2*rand.Float64() - 1)
	return time.Duration(delay + jitter)
}
