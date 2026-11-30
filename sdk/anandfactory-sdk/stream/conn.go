// Package stream provides a WebSocket streaming client for the AnandFactory media engine.
//
// A Conn manages the full lifecycle: session acquisition, HELLO/RESUME handshake,
// binary v2 frame encoding with CRC32, durable ack tracking, and auto-reconnect.
//
//	conn, err := stream.Dial(ctx, client, "OMI-G8D722N32RL2", nil)
//	if err != nil { ... }
//	defer conn.Close()
//
//	seq, err := conn.Send(ctx, &stream.Frame{
//	    MediaType:  stream.MediaAudio,
//	    Codec:      stream.CodecOpus,
//	    SampleRate: 16000,
//	    Channels:   1,
//	    DurationMs: 20,
//	    Data:       opusPacket,
//	})
package stream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// DialOption configures a Conn before the handshake.
type DialOption struct {
	// UID is an optional user ID for linking this device to a user account.
	UID string

	// RelayID identifies the relay (e.g. phone app instance) forwarding frames.
	RelayID string

	// Lane selects the primary ingest lane (0=audio, 10=video). Default: 0.
	Lane int

	// SafeSeq is the last chunk_seq the client knows was durably acked.
	// On reconnect, the server uses this to calculate the resume watermark.
	SafeSeq uint64

	// SuppressSoftAck disables per-frame soft_ack messages from the server.
	// Use when the client doesn't need per-frame confirmation (reduces WS traffic).
	SuppressSoftAck bool

	// Logger overrides the default slog.Default() logger.
	Logger *slog.Logger

	// Reconnect enables auto-reconnect on disconnect. Default: true.
	// Set to false for one-shot connections (e.g. file upload relay).
	Reconnect *bool

	// ReconnectInterval is the base delay between reconnect attempts. Default: 2s.
	// Actual delay uses exponential backoff capped at 30s.
	ReconnectInterval time.Duration

	// OnDisconnect is called when the connection drops (before reconnect).
	OnDisconnect func(err error)

	// OnReconnect is called after a successful reconnect.
	OnReconnect func(watermark uint64)
}

func (o *DialOption) logger() *slog.Logger {
	if o != nil && o.Logger != nil {
		return o.Logger
	}
	return slog.Default()
}

func (o *DialOption) reconnectEnabled() bool {
	if o != nil && o.Reconnect != nil {
		return *o.Reconnect
	}
	return true
}

func (o *DialOption) reconnectInterval() time.Duration {
	if o != nil && o.ReconnectInterval > 0 {
		return o.ReconnectInterval
	}
	return 2 * time.Second
}

// SessionProvider obtains a WebSocket endpoint and session token.
// The SDK Client satisfies this via MediaStreamEndpoint + ensureMediaSession.
type SessionProvider interface {
	// MediaStreamSession returns the WS endpoint URL and bearer token for the given device.
	MediaStreamSession(ctx context.Context, rootID string) (wsURL, token string, err error)
}

// helloMsg is sent to the server on connect.
type helloMsg struct {
	UID             string `json:"uid,omitempty"`
	RootID          string `json:"root_id"`
	RelayID         string `json:"relay_id,omitempty"`
	Lane            int    `json:"lane"`
	SafeSeq         uint64 `json:"safe_seq"`
	SuppressSoftAck bool   `json:"suppress_soft_ack,omitempty"`
}

// resumeMsg is the server's response to HELLO.
type resumeMsg struct {
	Type       string `json:"type"`
	Watermark  uint64 `json:"watermark"`
	HoldingKey string `json:"holding_key"`
}

// serverMsg is a union type for all server→client JSON messages.
type serverMsg struct {
	Type     string   `json:"type"`
	ChunkSeq uint64   `json:"chunk_seq,omitempty"` // soft_ack
	Safe     []uint64 `json:"safe,omitempty"`       // durable_ack
	Error    string   `json:"error,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}

// Conn is a streaming connection to the AnandFactory media engine.
type Conn struct {
	rootID   string
	opts     *DialOption
	provider SessionProvider
	log      *slog.Logger

	ws   *websocket.Conn
	wsMu sync.Mutex

	acks *AckTracker
	seq  atomic.Uint64

	closed   atomic.Bool
	closeCh  chan struct{}
	readDone chan struct{}
}

// Dial connects to the media engine for the given device and completes the HELLO/RESUME handshake.
func Dial(ctx context.Context, provider SessionProvider, rootID string, opts *DialOption) (*Conn, error) {
	if opts == nil {
		opts = &DialOption{}
	}

	c := &Conn{
		rootID:   rootID,
		opts:     opts,
		provider: provider,
		log:      opts.logger().With("root_id", rootID),
		acks:     NewAckTracker(opts.SafeSeq),
		closeCh:  make(chan struct{}),
		readDone: make(chan struct{}),
	}
	c.seq.Store(opts.SafeSeq)

	if err := c.connect(ctx); err != nil {
		return nil, err
	}

	go c.readLoop()

	return c, nil
}

// connect performs a single connect + handshake cycle.
func (c *Conn) connect(ctx context.Context) error {
	wsURL, token, err := c.provider.MediaStreamSession(ctx, c.rootID)
	if err != nil {
		return fmt.Errorf("session: %w", err)
	}

	// Append token as query param (media engine auth)
	sep := "?"
	if strings.Contains(wsURL, "?") {
		sep = "&"
	}
	wsURL = wsURL + sep + "token=" + token

	ws, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return fmt.Errorf("ws dial: %w", err)
	}

	hello := helloMsg{
		RootID:          c.rootID,
		Lane:            c.opts.Lane,
		SafeSeq:         c.acks.Watermark(),
		SuppressSoftAck: c.opts.SuppressSoftAck,
	}
	if c.opts != nil {
		hello.UID = c.opts.UID
		hello.RelayID = c.opts.RelayID
	}

	if err := ws.WriteJSON(hello); err != nil {
		ws.Close()
		return fmt.Errorf("hello: %w", err)
	}

	var resume resumeMsg
	if err := ws.ReadJSON(&resume); err != nil {
		ws.Close()
		return fmt.Errorf("resume: %w", err)
	}
	if resume.Type != "resume" {
		ws.Close()
		return fmt.Errorf("unexpected response type: %s", resume.Type)
	}

	c.wsMu.Lock()
	c.ws = ws
	c.wsMu.Unlock()

	c.log.Info("connected", "watermark", resume.Watermark, "holding_key", resume.HoldingKey[:8]+"...")
	return nil
}

// Send encodes and transmits a frame. Returns the assigned chunk_seq.
// The frame's ChunkSeq field is set automatically (monotonically increasing).
func (c *Conn) Send(ctx context.Context, f *Frame) (uint64, error) {
	if c.closed.Load() {
		return 0, ErrClosed
	}

	seq := c.seq.Add(1)
	f.ChunkSeq = seq
	if f.RelayAt == 0 {
		f.RelayAt = time.Now().UnixMilli()
	}
	if f.RootAt == 0 {
		f.RootAt = f.RelayAt
	}

	wire := f.Marshal()

	c.wsMu.Lock()
	ws := c.ws
	c.wsMu.Unlock()

	if ws == nil {
		return 0, ErrDisconnected
	}

	if err := ws.WriteMessage(websocket.BinaryMessage, wire); err != nil {
		return 0, fmt.Errorf("send: %w", err)
	}

	return seq, nil
}

// Acks returns the AckTracker for observing delivery confirmations.
func (c *Conn) Acks() *AckTracker {
	return c.acks
}

// Close gracefully shuts down the connection.
func (c *Conn) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	close(c.closeCh)

	c.wsMu.Lock()
	ws := c.ws
	c.wsMu.Unlock()

	if ws != nil {
		ws.WriteMessage(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		ws.Close()
	}

	<-c.readDone
	return nil
}

// readLoop reads server messages (soft_ack, durable_ack, error) and handles reconnect.
func (c *Conn) readLoop() {
	defer close(c.readDone)

	for {
		c.wsMu.Lock()
		ws := c.ws
		c.wsMu.Unlock()

		if ws == nil || c.closed.Load() {
			return
		}

		_, raw, err := ws.ReadMessage()
		if err != nil {
			if c.closed.Load() {
				return
			}

			c.log.Warn("disconnected", "err", err)
			if c.opts.OnDisconnect != nil {
				c.opts.OnDisconnect(err)
			}

			if !c.opts.reconnectEnabled() {
				return
			}

			c.reconnectLoop()
			continue
		}

		var msg serverMsg
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}

		switch msg.Type {
		case "soft_ack":
			// Soft acks are informational — frame received in memory, not yet durable.
		case "durable_ack":
			c.acks.Ack(msg.Safe)
		case "error":
			c.log.Error("server error", "error", msg.Error, "reason", msg.Reason)
			if msg.Error == "limit_exceeded" {
				c.Close()
				return
			}
		}
	}
}

// reconnectLoop attempts reconnect with exponential backoff.
func (c *Conn) reconnectLoop() {
	base := c.opts.reconnectInterval()
	delay := base
	maxDelay := 30 * time.Second
	attempt := 0

	for {
		if c.closed.Load() {
			return
		}

		select {
		case <-c.closeCh:
			return
		case <-time.After(delay):
		}

		attempt++
		c.log.Info("reconnecting", "attempt", attempt, "delay", delay)

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := c.connect(ctx)
		cancel()

		if err == nil {
			c.log.Info("reconnected", "attempt", attempt, "watermark", c.acks.Watermark())
			if c.opts.OnReconnect != nil {
				c.opts.OnReconnect(c.acks.Watermark())
			}
			return
		}

		c.log.Warn("reconnect failed", "attempt", attempt, "err", err)
		delay = delay * 2
		if delay > maxDelay {
			delay = maxDelay
		}
	}
}

var (
	ErrClosed       = errors.New("stream: connection closed")
	ErrDisconnected = errors.New("stream: not connected")
)
