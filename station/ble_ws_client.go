package station

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// bleWSClient implements BLE operations over a single WebSocket connection.
// Used by BleakBridgeBLEHost on macOS. Android companion keeps HTTP.
type bleWSClient struct {
	port int
	conn *websocket.Conn

	mu       sync.Mutex
	nextID   atomic.Uint64
	pending  map[string]chan WSEnvelope // request ID → response channel
	notifyMu sync.RWMutex
	notify   map[string]func([]byte) // "handle:uuid" → callback
	closed   chan struct{}
}

func newBLEWSClient(port int) *bleWSClient {
	return &bleWSClient{
		port:    port,
		pending: make(map[string]chan WSEnvelope),
		notify:  make(map[string]func([]byte)),
		closed:  make(chan struct{}),
	}
}

func (c *bleWSClient) Connect() error {
	url := fmt.Sprintf("ws://127.0.0.1:%d/ws", c.port)
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		return fmt.Errorf("ws connect: %w", err)
	}
	if tc, ok := conn.UnderlyingConn().(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	c.conn = conn
	go c.readLoop()
	return nil
}

func (c *bleWSClient) Close() {
	select {
	case <-c.closed:
		return
	default:
	}
	close(c.closed)
	if c.conn != nil {
		c.conn.Close()
	}
	c.mu.Lock()
	for _, ch := range c.pending {
		close(ch)
	}
	c.pending = make(map[string]chan WSEnvelope)
	c.mu.Unlock()
}

// Reconnect closes the existing connection and establishes a new one.
// Used after companion app restarts (e.g., BLE toggle cycle).
func (c *bleWSClient) Reconnect() error {
	if c.conn != nil {
		c.conn.Close()
	}
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	c.mu.Lock()
	for _, ch := range c.pending {
		close(ch)
	}
	c.pending = make(map[string]chan WSEnvelope)
	c.mu.Unlock()
	c.notifyMu.Lock()
	c.notify = make(map[string]func([]byte))
	c.notifyMu.Unlock()

	c.closed = make(chan struct{})
	url := fmt.Sprintf("ws://127.0.0.1:%d/ws", c.port)
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		return fmt.Errorf("ws reconnect: %w", err)
	}
	c.conn = conn
	go c.readLoop()
	return nil
}

func (c *bleWSClient) allocID() string {
	return fmt.Sprintf("%d", c.nextID.Add(1))
}

func (c *bleWSClient) send(msgType string, id string, payload interface{}) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	env := WSEnvelope{Type: msgType, ID: id, Data: data}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn.WriteJSON(env)
}

func (c *bleWSClient) request(ctx context.Context, msgType string, payload interface{}) (WSEnvelope, error) {
	id := c.allocID()
	ch := make(chan WSEnvelope, 1)

	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	if err := c.send(msgType, id, payload); err != nil {
		return WSEnvelope{}, err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return WSEnvelope{}, fmt.Errorf("connection closed")
		}
		if resp.Type == WSMsgError {
			var errData WSErrorData
			json.Unmarshal(resp.Data, &errData)
			return WSEnvelope{}, fmt.Errorf("%s", errData.Error)
		}
		return resp, nil
	case <-ctx.Done():
		return WSEnvelope{}, ctx.Err()
	}
}

func (c *bleWSClient) readLoop() {
	defer func() {
		select {
		case <-c.closed:
		default:
			close(c.closed)
		}
	}()

	for {
		var env WSEnvelope
		if err := c.conn.ReadJSON(&env); err != nil {
			return
		}

		if env.Type == WSMsgNotification {
			var notif WSNotificationData
			if json.Unmarshal(env.Data, &notif) == nil {
				key := notif.Handle + ":" + notif.UUID
				c.notifyMu.RLock()
				handler := c.notify[key]
				c.notifyMu.RUnlock()
				if handler != nil {
					if decoded, err := base64.StdEncoding.DecodeString(notif.Data); err == nil {
						handler(decoded)
					}
				}
			}
			continue
		}

		if env.ID != "" {
			c.mu.Lock()
			ch, ok := c.pending[env.ID]
			c.mu.Unlock()
			if ok {
				ch <- env
			}
		}
	}
}

// --- BLEHost operations ---

func (c *bleWSClient) Scan(ctx context.Context, timeout int) ([]BLEDevice, error) {
	resp, err := c.request(ctx, WSMsgScan, WSScanReq{Timeout: timeout})
	if err != nil {
		return nil, fmt.Errorf("BLE scan: %w", err)
	}
	var result WSScanResult
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		return nil, fmt.Errorf("parse scan: %w", err)
	}
	devices := make([]BLEDevice, len(result.Devices))
	for i, d := range result.Devices {
		devices[i] = BLEDevice{Address: d.Address, Name: d.Name, RSSI: d.RSSI}
	}
	return devices, nil
}

func (c *bleWSClient) BLEConnect(ctx context.Context, addr string) (BLEConnection, error) {
	resp, err := c.request(ctx, WSMsgConnect, WSConnectReq{Address: addr})
	if err != nil {
		return nil, fmt.Errorf("BLE connect %s: %w", addr, err)
	}
	var result WSConnectedResult
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		return nil, fmt.Errorf("parse connect: %w", err)
	}
	return &wsBLEConnection{client: c, handle: result.Handle, mtu: result.MTU}, nil
}

// --- BLEConnection ---

type wsBLEConnection struct {
	client *bleWSClient
	handle string
	mtu    int
}

func (c *wsBLEConnection) DiscoverServices() ([]BLEService, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := c.client.request(ctx, WSMsgServices, WSHandleReq{Handle: c.handle})
	if err != nil {
		return nil, fmt.Errorf("discover services: %w", err)
	}
	var result WSServicesResult
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		return nil, fmt.Errorf("parse services: %w", err)
	}
	services := make([]BLEService, len(result.Services))
	for i, s := range result.Services {
		chars := make([]BLECharacteristic, len(s.Characteristics))
		for j, ch := range s.Characteristics {
			chars[j] = BLECharacteristic{UUID: ch.UUID, Properties: ch.Properties}
		}
		services[i] = BLEService{UUID: s.UUID, Characteristics: chars}
	}
	return services, nil
}

func (c *wsBLEConnection) ReadCharacteristic(uuid string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := c.client.request(ctx, WSMsgRead, WSReadReq{Handle: c.handle, UUID: uuid})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", uuid, err)
	}
	var result WSReadResultData
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		return nil, fmt.Errorf("parse read: %w", err)
	}
	return base64.StdEncoding.DecodeString(result.Data)
}

func (c *wsBLEConnection) WriteCharacteristic(uuid string, data []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	encoded := base64.StdEncoding.EncodeToString(data)
	_, err := c.client.request(ctx, WSMsgWrite, WSWriteReq{Handle: c.handle, UUID: uuid, Data: encoded})
	if err != nil {
		return fmt.Errorf("write %s: %w", uuid, err)
	}
	return nil
}

func (c *wsBLEConnection) EnableNotifications(uuid string, handler func(data []byte)) error {
	key := c.handle + ":" + uuid
	c.client.notifyMu.Lock()
	c.client.notify[key] = handler
	c.client.notifyMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.client.request(ctx, WSMsgNotifyStart, WSNotifyStartReq{
		Handle: c.handle, UUID: uuid, Duration: 0,
	})
	if err != nil {
		c.client.notifyMu.Lock()
		delete(c.client.notify, key)
		c.client.notifyMu.Unlock()
		return fmt.Errorf("notify %s: %w", uuid, err)
	}
	return nil
}

func (c *wsBLEConnection) MTU() int { return c.mtu }

func (c *wsBLEConnection) Disconnect() error {
	// Remove all notification handlers for this connection
	c.client.notifyMu.Lock()
	for key := range c.client.notify {
		if len(key) > len(c.handle) && key[:len(c.handle)+1] == c.handle+":" {
			delete(c.client.notify, key)
		}
	}
	c.client.notifyMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.client.request(ctx, WSMsgDisconnect, WSHandleReq{Handle: c.handle})
	return err
}

// --- Audio operations (via same WebSocket) ---

func (c *bleWSClient) AudioPlay(path string, loop bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.request(ctx, WSMsgAudioPlay, WSAudioPlayReq{Path: path, Loop: loop})
	return err
}

func (c *bleWSClient) AudioStop() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.request(ctx, WSMsgAudioStop, struct{}{})
	return err
}

func (c *bleWSClient) AudioStatus() (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := c.request(ctx, WSMsgAudioStatus, struct{}{})
	if err != nil {
		return false, err
	}
	var result WSAudioStatusResult
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		return false, err
	}
	return result.Playing, nil
}
