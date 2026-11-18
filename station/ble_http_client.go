package station

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// bleHTTPClient implements BLE operations over the companion app HTTP protocol.
// Shared by both BleakBridgeBLEHost (macOS) and AndroidBLEHost (Android).
type bleHTTPClient struct {
	port int
}

func newBLEHTTPClient(port int) *bleHTTPClient {
	return &bleHTTPClient{port: port}
}

func (c *bleHTTPClient) apiURL(path string) string {
	return fmt.Sprintf("http://127.0.0.1:%d%s", c.port, path)
}

func (c *bleHTTPClient) Scan(ctx context.Context, timeout int) ([]BLEDevice, error) {
	url := fmt.Sprintf("%s/ble/scan?timeout=%d", c.apiURL(""), timeout)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	client := &http.Client{Timeout: time.Duration(timeout+5) * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("BLE scan: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("BLE scan HTTP %d: %s", resp.StatusCode, body)
	}

	var raw []struct {
		Address string `json:"address"`
		Name    string `json:"name"`
		RSSI    int    `json:"rssi"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parse scan: %w", err)
	}

	devices := make([]BLEDevice, len(raw))
	for i, r := range raw {
		devices[i] = BLEDevice{Address: r.Address, Name: r.Name, RSSI: r.RSSI}
	}
	return devices, nil
}

func (c *bleHTTPClient) Connect(ctx context.Context, addr string) (BLEConnection, error) {
	payload := fmt.Sprintf(`{"address":%q}`, addr)
	req, _ := http.NewRequestWithContext(ctx, "POST", c.apiURL("/ble/connect"), strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("BLE connect %s: %w", addr, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("BLE connect HTTP %d: %s", resp.StatusCode, body)
	}

	var result struct {
		Handle string `json:"handle"`
		MTU    int    `json:"mtu"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("parse connect: %w", err)
	}

	return &httpBLEConnection{
		client: c,
		handle: result.Handle,
		mtu:    result.MTU,
	}, nil
}

// httpBLEConnection implements BLEConnection over the HTTP BLE API.
type httpBLEConnection struct {
	client *bleHTTPClient
	handle string
	mtu    int
}

func (c *httpBLEConnection) DiscoverServices() ([]BLEService, error) {
	url := fmt.Sprintf("%s/ble/services?handle=%s", c.client.apiURL(""), c.handle)
	resp, err := http.Get(url)
	if err != nil {
		return nil, fmt.Errorf("discover services: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("discover services HTTP %d: %s", resp.StatusCode, body)
	}

	var services []BLEService
	if err := json.Unmarshal(body, &services); err != nil {
		return nil, fmt.Errorf("parse services: %w", err)
	}
	return services, nil
}

func (c *httpBLEConnection) ReadCharacteristic(uuid string) ([]byte, error) {
	payload := fmt.Sprintf(`{"handle":%q,"uuid":%q}`, c.handle, uuid)
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Post(c.client.apiURL("/ble/read"), "application/json", strings.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", uuid, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("read %s HTTP %d: %s", uuid, resp.StatusCode, body)
	}

	var result struct {
		Data  string `json:"data"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("parse read %s: %w (body: %s)", uuid, err, body)
	}
	if result.Error != "" {
		return nil, fmt.Errorf("read %s: companion error: %s", uuid, result.Error)
	}
	return base64.StdEncoding.DecodeString(result.Data)
}

func (c *httpBLEConnection) WriteCharacteristic(uuid string, data []byte) error {
	encoded := base64.StdEncoding.EncodeToString(data)
	payload := fmt.Sprintf(`{"handle":%q,"uuid":%q,"data":%q}`, c.handle, uuid, encoded)
	resp, err := http.Post(c.client.apiURL("/ble/write"), "application/json", strings.NewReader(payload))
	if err != nil {
		return fmt.Errorf("write %s: %w", uuid, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("write %s: HTTP %d", uuid, resp.StatusCode)
	}
	return nil
}

func (c *httpBLEConnection) EnableNotifications(uuid string, handler func(data []byte)) error {
	payload := fmt.Sprintf(`{"handle":%q,"uuid":%q}`, c.handle, uuid)
	resp, err := http.Post(c.client.apiURL("/ble/notify"), "application/json", strings.NewReader(payload))
	if err != nil {
		return fmt.Errorf("notify %s: %w", uuid, err)
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return fmt.Errorf("notify %s: HTTP %d: %s", uuid, resp.StatusCode, body)
	}

	fmt.Printf("  [ble] Notification subscription started for %s (HTTP %d, Content-Type: %s)\n",
		uuid, resp.StatusCode, resp.Header.Get("Content-Type"))

	go func() {
		defer resp.Body.Close()
		n := 0
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 256*1024), 256*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" || line == ": keepalive" {
				continue
			}
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			jsonStr := strings.TrimPrefix(line, "data: ")
			var evt struct {
				Data  string `json:"data"`
				Done  bool   `json:"done"`
				Error string `json:"error"`
			}
			if json.Unmarshal([]byte(jsonStr), &evt) != nil {
				continue
			}
			if evt.Done {
				fmt.Printf("  [ble] Notification stream done after %d events\n", n)
				return
			}
			if evt.Error != "" {
				fmt.Printf("  [ble] Notification error: %s\n", evt.Error)
				return
			}
			if evt.Data != "" {
				if decoded, err := base64.StdEncoding.DecodeString(evt.Data); err == nil {
					n++
					handler(decoded)
				}
			}
		}
		if err := scanner.Err(); err != nil {
			fmt.Printf("  [ble] Notification stream error: %v (after %d events)\n", err, n)
		} else {
			fmt.Printf("  [ble] Notification stream closed (after %d events)\n", n)
		}
	}()
	return nil
}

func (c *httpBLEConnection) MTU() int { return c.mtu }

func (c *httpBLEConnection) Disconnect() error {
	payload := fmt.Sprintf(`{"handle":%q}`, c.handle)
	resp, err := http.Post(c.client.apiURL("/ble/disconnect"), "application/json", strings.NewReader(payload))
	if err != nil {
		return fmt.Errorf("disconnect: %w", err)
	}
	resp.Body.Close()
	return nil
}
