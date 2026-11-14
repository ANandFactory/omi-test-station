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
)

// RawClient provides untyped HTTP access through the SDK's transport layer.
// Use this when you need raw JSON bytes (e.g., CLI --json output) or for
// endpoints not yet covered by typed methods.
//
//	raw := c.Raw()
//	data, err := raw.Get(ctx, "/products")
type RawClient struct {
	c *Client
}

// Raw returns a client for making untyped API requests.
// All requests go through the same transport (auth, retry, hooks, rate limiting).
func (c *Client) Raw() *RawClient {
	return &RawClient{c: c}
}

func (r *RawClient) Get(ctx context.Context, path string) ([]byte, error) {
	return r.c.do(ctx, "GET", path, nil, "")
}

func (r *RawClient) Post(ctx context.Context, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return r.c.do(ctx, "POST", path, bytes.NewReader(data), "application/json")
}

func (r *RawClient) Put(ctx context.Context, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return r.c.do(ctx, "PUT", path, bytes.NewReader(data), "application/json")
}

func (r *RawClient) Patch(ctx context.Context, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return r.c.do(ctx, "PATCH", path, bytes.NewReader(data), "application/json")
}

func (r *RawClient) Delete(ctx context.Context, path string) ([]byte, error) {
	return r.c.do(ctx, "DELETE", path, nil, "")
}

func (r *RawClient) UploadFile(ctx context.Context, path, fieldName, filePath, category string, extraFields ...string) ([]byte, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	defer file.Close()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	if category != "" {
		w.WriteField("category", category)
	}
	for i := 0; i+1 < len(extraFields); i += 2 {
		w.WriteField(extraFields[i], extraFields[i+1])
	}

	part, err := w.CreateFormFile(fieldName, filepath.Base(filePath))
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, file); err != nil {
		return nil, err
	}
	w.Close()

	return r.c.do(ctx, "POST", path, &buf, w.FormDataContentType())
}

func (r *RawClient) UploadMultiFiles(ctx context.Context, path string, files map[string]string, fields map[string]string) ([]byte, error) {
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

	return r.c.do(ctx, "POST", path, &buf, w.FormDataContentType())
}

// PostMultipart sends a pre-built multipart body through the SDK transport.
// Use this when UploadFile/UploadMultiFiles don't fit (e.g., multiple files on the same form field).
func (r *RawClient) PostMultipart(ctx context.Context, path string, body io.Reader, contentType string) ([]byte, error) {
	return r.c.do(ctx, "POST", path, body, contentType)
}

func (r *RawClient) DownloadToFile(ctx context.Context, path, destPath string, useServerName bool) error {
	req, err := http.NewRequestWithContext(ctx, "GET", r.c.url(path), nil)
	if err != nil {
		return err
	}

	resp, err := r.c.transport.do(req)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(resp.Body)
		return parseAPIError(resp, data)
	}

	if useServerName {
		if cd := resp.Header.Get("Content-Disposition"); cd != "" {
			if fn := parseFilename(cd); fn != "" {
				destPath = fn
			}
		}
	}

	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()

	written, err := io.Copy(out, resp.Body)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Downloaded %s (%.1f MB)\n", destPath, float64(written)/(1024*1024))
	return nil
}
