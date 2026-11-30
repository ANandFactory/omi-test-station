package stream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakeMediaServer simulates the media engine WS handshake and ack flow.
type fakeMediaServer struct {
	t          *testing.T
	srv        *httptest.Server
	upgrader   websocket.Upgrader
	mu         sync.Mutex
	frames     [][]byte
	autoAck    bool // when true, durable_ack every received frame
	helloCount int
}

func newFakeServer(t *testing.T) *fakeMediaServer {
	t.Helper()
	fs := &fakeMediaServer{
		t:        t,
		upgrader: websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }},
	}
	fs.srv = httptest.NewServer(http.HandlerFunc(fs.handle))
	t.Cleanup(fs.srv.Close)
	return fs
}

func (fs *fakeMediaServer) handle(w http.ResponseWriter, r *http.Request) {
	conn, err := fs.upgrader.Upgrade(w, r, nil)
	if err != nil {
		fs.t.Logf("upgrade: %v", err)
		return
	}
	defer conn.Close()

	// Read HELLO
	var hello helloMsg
	if err := conn.ReadJSON(&hello); err != nil {
		fs.t.Logf("hello read: %v", err)
		return
	}

	fs.mu.Lock()
	fs.helloCount++
	fs.mu.Unlock()

	// Send RESUME
	resume := resumeMsg{
		Type:       "resume",
		Watermark:  hello.SafeSeq,
		HoldingKey: "test-holding-key-1234567890",
	}
	if err := conn.WriteJSON(resume); err != nil {
		fs.t.Logf("resume write: %v", err)
		return
	}

	// Read frames
	for {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if msgType == websocket.BinaryMessage {
			frame, err := ParseFrame(data)

			fs.mu.Lock()
			fs.frames = append(fs.frames, data)
			shouldAck := fs.autoAck
			fs.mu.Unlock()

			if err == nil && !hello.SuppressSoftAck {
				conn.WriteJSON(serverMsg{Type: "soft_ack", ChunkSeq: frame.ChunkSeq})
			}

			if shouldAck && frame != nil {
				conn.WriteJSON(serverMsg{Type: "durable_ack", Safe: []uint64{frame.ChunkSeq}})
			}
		}
	}
}

func (fs *fakeMediaServer) wsURL() string {
	return strings.Replace(fs.srv.URL, "http://", "ws://", 1)
}

func (fs *fakeMediaServer) frameCount() int {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return len(fs.frames)
}

func TestDialAndSend(t *testing.T) {
	t.Parallel()

	fs := newFakeServer(t)
	provider := StaticSession(fs.wsURL(), "test-token")

	ctx := context.Background()
	noReconnect := false
	conn, err := Dial(ctx, provider, "TEST-DEVICE-001", &DialOption{
		UID:       "user123",
		RelayID:   "relay-phone",
		Reconnect: &noReconnect,
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Send 5 audio frames
	for i := 0; i < 5; i++ {
		seq, err := conn.Send(ctx, &Frame{
			MediaType:  MediaAudio,
			Codec:      CodecOpus,
			SampleRate: 16000,
			Channels:   1,
			DurationMs: 20,
			Data:       []byte("opus-packet-data"),
		})
		if err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		if seq != uint64(i+1) {
			t.Errorf("seq %d: got %d, want %d", i, seq, i+1)
		}
	}

	// Wait for frames to arrive
	time.Sleep(100 * time.Millisecond)

	if got := fs.frameCount(); got != 5 {
		t.Errorf("server received %d frames, want 5", got)
	}
}

func TestDialAndSendVideo(t *testing.T) {
	t.Parallel()

	fs := newFakeServer(t)
	provider := StaticSession(fs.wsURL(), "test-token")

	ctx := context.Background()
	noReconnect := false
	conn, err := Dial(ctx, provider, "TEST-VIDEO-001", &DialOption{
		Lane:      10,
		Reconnect: &noReconnect,
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Send a video frame
	seq, err := conn.Send(ctx, &Frame{
		MediaType:  MediaVideo,
		Codec:      CodecH264,
		SampleRate: 320,
		Channels:   240,
		DurationMs: 33,
		Data:       make([]byte, 2048),
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if seq != 1 {
		t.Errorf("seq: got %d, want 1", seq)
	}

	time.Sleep(100 * time.Millisecond)

	if got := fs.frameCount(); got != 1 {
		t.Errorf("server received %d frames, want 1", got)
	}
}

func TestDurableAck(t *testing.T) {
	t.Parallel()

	fs := newFakeServer(t)
	provider := StaticSession(fs.wsURL(), "test-token")

	ctx := context.Background()
	noReconnect := false
	conn, err := Dial(ctx, provider, "TEST-ACK-001", &DialOption{Reconnect: &noReconnect})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Configure server to auto-ack
	fs.mu.Lock()
	fs.autoAck = true
	fs.mu.Unlock()

	acked := make(chan uint64, 10)
	conn.Acks().OnDurableAck(func(seq uint64) {
		acked <- seq
	})

	conn.Send(ctx, &Frame{
		MediaType:  MediaAudio,
		Codec:      CodecOpus,
		DurationMs: 20,
		Data:       []byte("test"),
	})

	select {
	case seq := <-acked:
		if seq != 1 {
			t.Errorf("acked seq: got %d, want 1", seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for durable_ack")
	}
}

func TestSendAfterClose(t *testing.T) {
	t.Parallel()

	fs := newFakeServer(t)
	provider := StaticSession(fs.wsURL(), "test-token")

	ctx := context.Background()
	noReconnect := false
	conn, err := Dial(ctx, provider, "TEST-CLOSE-001", &DialOption{Reconnect: &noReconnect})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	conn.Close()

	_, err = conn.Send(ctx, &Frame{Data: []byte("x")})
	if err != ErrClosed {
		t.Errorf("send after close: got %v, want ErrClosed", err)
	}
}

func TestSuppressSoftAck(t *testing.T) {
	t.Parallel()

	fs := newFakeServer(t)
	provider := StaticSession(fs.wsURL(), "test-token")

	ctx := context.Background()
	noReconnect := false
	conn, err := Dial(ctx, provider, "TEST-SUPPRESS-001", &DialOption{
		SuppressSoftAck: true,
		Reconnect:       &noReconnect,
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	conn.Send(ctx, &Frame{
		MediaType:  MediaAudio,
		Codec:      CodecOpus,
		DurationMs: 20,
		Data:       []byte("test"),
	})

	time.Sleep(100 * time.Millisecond)
	if got := fs.frameCount(); got != 1 {
		t.Errorf("server received %d frames, want 1", got)
	}
}

func TestFrameIntegrity(t *testing.T) {
	t.Parallel()

	fs := newFakeServer(t)
	provider := StaticSession(fs.wsURL(), "test-token")

	ctx := context.Background()
	noReconnect := false
	conn, err := Dial(ctx, provider, "TEST-INTEGRITY-001", &DialOption{Reconnect: &noReconnect})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	payload := []byte("specific audio payload for integrity check")
	conn.Send(ctx, &Frame{
		MediaType:   MediaAudio,
		Codec:       CodecOpus,
		SampleRate:  16000,
		Channels:    1,
		DurationMs:  20,
		LiveOrdinal: 42,
		Data:        payload,
	})

	time.Sleep(100 * time.Millisecond)

	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.frames) != 1 {
		t.Fatalf("expected 1 frame, got %d", len(fs.frames))
	}

	// Parse what the server received
	parsed, err := ParseFrame(fs.frames[0])
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.ChunkSeq != 1 {
		t.Errorf("ChunkSeq: got %d, want 1", parsed.ChunkSeq)
	}
	if parsed.MediaType != MediaAudio {
		t.Errorf("MediaType: got %d, want %d", parsed.MediaType, MediaAudio)
	}
	if parsed.Codec != CodecOpus {
		t.Errorf("Codec: got %d, want %d", parsed.Codec, CodecOpus)
	}
	if parsed.LiveOrdinal != 42 {
		t.Errorf("LiveOrdinal: got %d, want 42", parsed.LiveOrdinal)
	}
	if string(parsed.Data) != string(payload) {
		t.Errorf("Data: got %q, want %q", parsed.Data, payload)
	}
}

func TestClientAdapterEndpointConversion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		endpoint string
		wantWS   string
	}{
		{"https", "https://media.example.com", "wss://media.example.com/stream"},
		{"http", "http://localhost:9460", "ws://localhost:9460/stream"},
		{"trailing slash", "https://media.example.com/", "wss://media.example.com/stream"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			adapter := &ClientAdapter{
				SessionFunc: func(ctx context.Context, rootID string) (string, string, error) {
					return tt.endpoint, "tok", nil
				},
			}
			wsURL, token, err := adapter.MediaStreamSession(context.Background(), "device")
			if err != nil {
				t.Fatalf("err: %v", err)
			}
			if wsURL != tt.wantWS {
				t.Errorf("wsURL: got %q, want %q", wsURL, tt.wantWS)
			}
			if token != "tok" {
				t.Errorf("token: got %q, want tok", token)
			}
		})
	}
}

// Verify the server msg JSON decoding works for all message types.
func TestServerMsgDecode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		json string
		want serverMsg
	}{
		{
			"soft_ack",
			`{"type":"soft_ack","chunk_seq":42}`,
			serverMsg{Type: "soft_ack", ChunkSeq: 42},
		},
		{
			"durable_ack",
			`{"type":"durable_ack","safe":[1,2,3]}`,
			serverMsg{Type: "durable_ack", Safe: []uint64{1, 2, 3}},
		},
		{
			"error",
			`{"type":"error","error":"limit_exceeded","reason":"daily quota"}`,
			serverMsg{Type: "error", Error: "limit_exceeded", Reason: "daily quota"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got serverMsg
			if err := json.Unmarshal([]byte(tt.json), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.Type != tt.want.Type {
				t.Errorf("type: got %q, want %q", got.Type, tt.want.Type)
			}
		})
	}
}

// Verify that the static provider returns the configured values.
func TestStaticSession(t *testing.T) {
	t.Parallel()

	p := StaticSession("ws://localhost:9460/stream", "test-token")
	url, tok, err := p.MediaStreamSession(context.Background(), "any-device")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if url != "ws://localhost:9460/stream" {
		t.Errorf("url: %q", url)
	}
	if tok != "test-token" {
		t.Errorf("token: %q", tok)
	}
}

func TestStaticSessionEmpty(t *testing.T) {
	t.Parallel()

	p := StaticSession("", "")
	_, _, err := p.MediaStreamSession(context.Background(), "device")
	if err == nil {
		t.Fatal("expected error for empty URL")
	}
}
