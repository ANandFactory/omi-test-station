package device

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestActivate(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/devices/activate" {
			t.Errorf("path: %s", r.URL.Path)
		}
		if r.Method != "POST" {
			t.Errorf("method: %s", r.Method)
		}

		var req struct {
			Serial         string `json:"serial"`
			ActivationCode string `json:"activation_code"`
		}
		json.NewDecoder(r.Body).Decode(&req)

		if req.Serial != "OMI-CV1-TEST1234" {
			t.Errorf("serial: %s", req.Serial)
		}
		if req.ActivationCode != "ABCD5678" {
			t.Errorf("activation_code: %s", req.ActivationCode)
		}

		json.NewEncoder(w).Encode(map[string]any{
			"device_token": "anf_dev_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			"recovery_key": "anf_rec_abcdef0123456789abcdef0123456789abcdef0123456789abcdef01234567",
			"device": map[string]string{
				"id":         "dev-001",
				"serial":     "OMI-CV1-TEST1234",
				"product_id": "prod-001",
				"status":     "activated",
			},
		})
	}))
	defer srv.Close()

	result, err := Activate(context.Background(), srv.URL, "OMI-CV1-TEST1234", "ABCD5678")
	if err != nil {
		t.Fatalf("activate: %v", err)
	}
	if result.Token == "" {
		t.Fatal("empty token")
	}
	if result.RecoveryKey == "" {
		t.Fatal("empty recovery key")
	}
	if !strings.HasPrefix(result.RecoveryKey, "anf_rec_") {
		t.Errorf("recovery key prefix: %s", result.RecoveryKey)
	}
	if result.Serial != "OMI-CV1-TEST1234" {
		t.Errorf("serial: %s", result.Serial)
	}
	if result.Info.ID != "dev-001" {
		t.Errorf("device id: %s", result.Info.ID)
	}
	if result.Device == nil {
		t.Fatal("nil device")
	}
	if result.Device.Token() != result.Token {
		t.Errorf("device token mismatch")
	}
}

func TestActivateError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		json.NewEncoder(w).Encode(map[string]string{"error": "invalid activation code"})
	}))
	defer srv.Close()

	_, err := Activate(context.Background(), srv.URL, "BAD-SERIAL", "WRONG")
	if err == nil {
		t.Fatal("expected error")
	}
	apiErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("expected *Error, got %T", err)
	}
	if apiErr.StatusCode != 403 {
		t.Errorf("status: %d", apiErr.StatusCode)
	}
	if !strings.Contains(apiErr.Message, "invalid activation code") {
		t.Errorf("message: %s", apiErr.Message)
	}
}

func TestNew(t *testing.T) {
	t.Parallel()

	dev := New("https://platform.example.com", "anf_dev_test123")
	if dev.Token() != "anf_dev_test123" {
		t.Errorf("token: %s", dev.Token())
	}
	if dev.baseURL != "https://platform.example.com" {
		t.Errorf("baseURL: %s", dev.baseURL)
	}
}

func TestSession(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/devices/sessions" {
			t.Errorf("path: %s", r.URL.Path)
		}
		auth := r.Header.Get("Authorization")
		if auth != "Bearer anf_dev_mytoken" {
			t.Errorf("auth: %s", auth)
		}

		var req struct {
			Service string `json:"service"`
		}
		json.NewDecoder(r.Body).Decode(&req)

		json.NewEncoder(w).Encode(map[string]string{
			"session_token": "anf_sess_abc123",
			"service":       req.Service,
			"endpoint":      "https://media.example.com",
			"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
		})
	}))
	defer srv.Close()

	dev := New(srv.URL, "anf_dev_mytoken")
	sess, err := dev.Session(context.Background(), "media")
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	if sess.SessionToken != "anf_sess_abc123" {
		t.Errorf("token: %s", sess.SessionToken)
	}
	if sess.Service != "media" {
		t.Errorf("service: %s", sess.Service)
	}
	if sess.Endpoint != "https://media.example.com" {
		t.Errorf("endpoint: %s", sess.Endpoint)
	}
}

func TestMediaStreamSession(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{
			"session_token": "anf_sess_ws123",
			"service":       "media",
			"endpoint":      "https://media.example.com",
			"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
		})
	}))
	defer srv.Close()

	dev := New(srv.URL, "anf_dev_mytoken")
	wsURL, token, err := dev.MediaStreamSession(context.Background(), "TEST-DEVICE")
	if err != nil {
		t.Fatalf("media session: %v", err)
	}
	if wsURL != "wss://media.example.com/stream" {
		t.Errorf("wsURL: %s", wsURL)
	}
	if token != "anf_sess_ws123" {
		t.Errorf("token: %s", token)
	}
}

func TestMediaStreamSessionHTTP(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{
			"session_token": "anf_sess_ws456",
			"service":       "media",
			"endpoint":      "http://localhost:9460",
			"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
		})
	}))
	defer srv.Close()

	dev := New(srv.URL, "anf_dev_mytoken")
	wsURL, _, err := dev.MediaStreamSession(context.Background(), "TEST-DEVICE")
	if err != nil {
		t.Fatalf("media session: %v", err)
	}
	if wsURL != "ws://localhost:9460/stream" {
		t.Errorf("wsURL: %s", wsURL)
	}
}

func TestInvoke(t *testing.T) {
	t.Parallel()

	var sessionCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/devices/sessions" {
			sessionCalls.Add(1)
			json.NewEncoder(w).Encode(map[string]string{
				"session_token": "anf_sess_inv",
				"service":       "invoke",
				"endpoint":      "SELF",
				"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
			})
			return
		}
		if r.URL.Path == "/api/v1/services/invoke" {
			auth := r.Header.Get("Authorization")
			if auth != "Bearer anf_sess_inv" {
				t.Errorf("invoke auth: %s", auth)
			}
			json.NewEncoder(w).Encode(map[string]any{
				"content":       "Hello, I'm an AI assistant.",
				"model":         "claude-sonnet-5-5",
				"input_tokens":  10,
				"output_tokens": 8,
			})
			return
		}
		t.Errorf("unexpected path: %s", r.URL.Path)
	}))
	defer srv.Close()

	dev := New(srv.URL, "anf_dev_mytoken")

	// Patch: the endpoint from session is "SELF", but we need to point it at the test server
	// In real use, the endpoint would be the actual AI proxy URL.
	// For testing, we override the session endpoint detection.
	// Actually, since the invoke method uses sess.Endpoint, and we returned "SELF",
	// let's return the actual test server URL as the endpoint.
	// Let me fix the mock to return the test server URL.

	// Better approach: return srv.URL as endpoint
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/devices/sessions" {
			json.NewEncoder(w).Encode(map[string]string{
				"session_token": "anf_sess_inv",
				"service":       "invoke",
				"endpoint":      srv.URL, // point back to first server for invoke call
				"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
			})
			return
		}
		t.Errorf("unexpected path on srv2: %s", r.URL.Path)
	}))
	defer srv2.Close()

	_ = dev // first device not used in this subtest
	dev2 := New(srv2.URL, "anf_dev_mytoken")
	result, err := dev2.Invoke(context.Background(), "anthropic", "claude-sonnet-5-5", []map[string]string{
		{"role": "user", "content": "Hello"},
	})
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if result.Content != "Hello, I'm an AI assistant." {
		t.Errorf("content: %s", result.Content)
	}
	if result.Model != "claude-sonnet-5-5" {
		t.Errorf("model: %s", result.Model)
	}
}

func TestTranscribe(t *testing.T) {
	t.Parallel()

	// Create a temp audio file
	dir := t.TempDir()
	audioPath := filepath.Join(dir, "test.wav")
	os.WriteFile(audioPath, []byte("RIFF-fake-wav-data"), 0644)

	sessionSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/devices/sessions" {
			json.NewEncoder(w).Encode(map[string]string{
				"session_token": "anf_sess_tr",
				"service":       "transcribe",
				"endpoint":      "ENDPOINT",
				"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
			})
			return
		}
	}))
	defer sessionSrv.Close()

	transcribeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/services/transcribe" {
			auth := r.Header.Get("Authorization")
			if auth != "Bearer anf_sess_tr" {
				t.Errorf("auth: %s", auth)
			}
			ct := r.Header.Get("Content-Type")
			if !strings.Contains(ct, "multipart/form-data") {
				t.Errorf("content-type: %s", ct)
			}
			err := r.ParseMultipartForm(10 << 20)
			if err != nil {
				t.Fatalf("parse multipart: %v", err)
			}
			if r.FormValue("provider_id") != "deepgram" {
				t.Errorf("provider: %s", r.FormValue("provider_id"))
			}
			file, _, err := r.FormFile("file")
			if err != nil {
				t.Fatalf("form file: %v", err)
			}
			data, _ := io.ReadAll(file)
			if string(data) != "RIFF-fake-wav-data" {
				t.Errorf("file data: %s", data)
			}
			json.NewEncoder(w).Encode(map[string]any{
				"text":     "hello world",
				"language": "en",
				"duration": 1.5,
			})
			return
		}
	}))
	defer transcribeSrv.Close()

	// Create a session server that returns the transcribe server as endpoint
	combinedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/devices/sessions" {
			json.NewEncoder(w).Encode(map[string]string{
				"session_token": "anf_sess_tr",
				"service":       "transcribe",
				"endpoint":      transcribeSrv.URL,
				"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
			})
			return
		}
	}))
	defer combinedSrv.Close()

	dev := New(combinedSrv.URL, "anf_dev_mytoken")
	result, err := dev.Transcribe(context.Background(), "deepgram", audioPath)
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if result.Text != "hello world" {
		t.Errorf("text: %s", result.Text)
	}
	if result.Language != "en" {
		t.Errorf("language: %s", result.Language)
	}
}

func TestHLSPlaylistURL(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{
			"session_token": "anf_sess_hls",
			"service":       "media",
			"endpoint":      "https://media.example.com",
			"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
		})
	}))
	defer srv.Close()

	dev := New(srv.URL, "anf_dev_mytoken")
	url, err := dev.HLSPlaylistURL(context.Background(), "DEVICE-001", 1700000000000, 1700000060000)
	if err != nil {
		t.Fatalf("hls: %v", err)
	}
	want := "https://media.example.com/v2/media/DEVICE-001/hls/playlist.m3u8?from=1700000000000&to=1700000060000&token=anf_sess_hls"
	if url != want {
		t.Errorf("url:\n  got:  %s\n  want: %s", url, want)
	}
}

func TestCleanURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input, want string
	}{
		{"https://example.com", "https://example.com"},
		{"https://example.com/", "https://example.com"},
		{"https://example.com///", "https://example.com"},
	}
	for _, tt := range tests {
		if got := cleanURL(tt.input); got != tt.want {
			t.Errorf("cleanURL(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestErrorFormat(t *testing.T) {
	t.Parallel()

	tests := []struct {
		err  *Error
		want string
	}{
		{&Error{StatusCode: 403, Message: "forbidden"}, "forbidden (403)"},
		{&Error{StatusCode: 500}, "HTTP 500"},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("Error(): %q, want %q", got, tt.want)
		}
	}
}

func TestActivationLock(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			// First activation succeeds
			json.NewEncoder(w).Encode(map[string]any{
				"device_token": "anf_dev_first",
				"recovery_key": "anf_rec_first",
				"device": map[string]string{
					"id": "dev-001", "serial": "OMI-CV1-LOCK", "product_id": "prod-001", "status": "activated",
				},
			})
		} else {
			// Second activation blocked (409)
			w.WriteHeader(409)
			json.NewEncoder(w).Encode(map[string]string{
				"error": "device already activated",
				"hint":  "Use POST /devices/recover with your recovery key to get a new device token.",
			})
		}
	}))
	defer srv.Close()

	// First activation succeeds
	r1, err := Activate(context.Background(), srv.URL, "OMI-CV1-LOCK", "CODE123")
	if err != nil {
		t.Fatalf("first activate: %v", err)
	}
	if r1.Token == "" {
		t.Fatal("empty token")
	}

	// Second activation returns 409
	_, err = Activate(context.Background(), srv.URL, "OMI-CV1-LOCK", "CODE123")
	if err == nil {
		t.Fatal("expected error on second activation")
	}
	apiErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("expected *Error, got %T", err)
	}
	if apiErr.StatusCode != 409 {
		t.Errorf("status: %d, want 409", apiErr.StatusCode)
	}
}

func TestRecover(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/devices/recover" {
			t.Errorf("path: %s", r.URL.Path)
		}
		var req struct {
			Serial      string `json:"serial"`
			RecoveryKey string `json:"recovery_key"`
		}
		json.NewDecoder(r.Body).Decode(&req)

		if req.Serial != "OMI-CV1-RECOVER" {
			t.Errorf("serial: %s", req.Serial)
		}
		if req.RecoveryKey != "anf_rec_mykey" {
			t.Errorf("recovery_key: %s", req.RecoveryKey)
		}

		json.NewEncoder(w).Encode(map[string]any{
			"device_token": "anf_dev_new_token",
			"device": map[string]string{
				"id": "dev-001", "serial": "OMI-CV1-RECOVER", "product_id": "prod-001", "status": "activated",
			},
		})
	}))
	defer srv.Close()

	dev, token, err := Recover(context.Background(), srv.URL, "OMI-CV1-RECOVER", "anf_rec_mykey")
	if err != nil {
		t.Fatalf("recover: %v", err)
	}
	if token != "anf_dev_new_token" {
		t.Errorf("token: %s", token)
	}
	if dev == nil {
		t.Fatal("nil device")
	}
	if dev.Token() != "anf_dev_new_token" {
		t.Errorf("device token: %s", dev.Token())
	}
}

func TestRecoverBadKey(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		json.NewEncoder(w).Encode(map[string]string{"error": "invalid recovery key"})
	}))
	defer srv.Close()

	_, _, err := Recover(context.Background(), srv.URL, "OMI-CV1-RECOVER", "anf_rec_wrong")
	if err == nil {
		t.Fatal("expected error")
	}
	apiErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("expected *Error, got %T", err)
	}
	if apiErr.StatusCode != 403 {
		t.Errorf("status: %d, want 403", apiErr.StatusCode)
	}
}
