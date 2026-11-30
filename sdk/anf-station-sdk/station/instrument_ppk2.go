package station

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// PPK2Profiler implements PowerProfiler by talking to ppk2_server.py via WebSocket.
type PPK2Profiler struct {
	addr   string
	conn   *websocket.Conn
	mu     sync.Mutex
	isOpen bool
}

func NewPPK2Profiler(addr string) *PPK2Profiler {
	if addr == "" {
		addr = "127.0.0.1:8587"
	}
	return &PPK2Profiler{addr: addr}
}

func (p *PPK2Profiler) Name() string { return fmt.Sprintf("ppk2:%s", p.addr) }
func (p *PPK2Profiler) IsOpen() bool { return p.isOpen }

func (p *PPK2Profiler) Open(ctx context.Context) error {
	if p.isOpen {
		return nil
	}

	u := url.URL{Scheme: "ws", Host: p.addr, Path: "/"}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return fmt.Errorf("connect to ppk2 server at %s: %w", p.addr, err)
	}
	p.conn = conn

	resp, err := p.send(map[string]interface{}{"cmd": "status"})
	if err != nil {
		conn.Close()
		return fmt.Errorf("ppk2 server status: %w", err)
	}
	if resp["initialized"] != true {
		conn.Close()
		return fmt.Errorf("ppk2 server not initialized (run with --voltage)")
	}

	p.isOpen = true
	fmt.Println("  PPK2: connected to server")
	return nil
}

func (p *PPK2Profiler) Close() error {
	if !p.isOpen {
		return nil
	}
	p.isOpen = false
	if p.conn != nil {
		p.conn.Close()
	}
	return nil
}

func (p *PPK2Profiler) SetVoltage(mV int) error {
	_, err := p.send(map[string]interface{}{"cmd": "set_voltage", "mv": mV})
	return err
}

func (p *PPK2Profiler) PowerOn() error {
	_, err := p.send(map[string]interface{}{"cmd": "power_on"})
	return err
}

func (p *PPK2Profiler) PowerOff() error {
	_, err := p.send(map[string]interface{}{"cmd": "power_off"})
	return err
}

func (p *PPK2Profiler) Measure(settleSec, sampleSec float64, csvPath string) (*PowerSamples, error) {
	if _, err := p.send(map[string]interface{}{"cmd": "start"}); err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}

	time.Sleep(time.Duration(settleSec * float64(time.Second)))

	if _, err := p.send(map[string]interface{}{"cmd": "flag", "name": "measure"}); err != nil {
		return nil, fmt.Errorf("flag: %w", err)
	}

	time.Sleep(time.Duration(sampleSec * float64(time.Second)))

	if _, err := p.send(map[string]interface{}{"cmd": "stop"}); err != nil {
		return nil, fmt.Errorf("stop: %w", err)
	}

	dumpPath := fmt.Sprintf("/tmp/ppk2_measure_%d.json", time.Now().UnixMilli())
	resp, err := p.send(map[string]interface{}{"cmd": "dump", "path": dumpPath})
	if err != nil {
		return nil, fmt.Errorf("dump: %w", err)
	}
	path, _ := resp["path"].(string)
	if path == "" {
		return nil, fmt.Errorf("dump returned no path")
	}
	defer os.Remove(path)

	samples, err := computePowerStats(path, csvPath)
	if err != nil {
		return nil, err
	}
	return samples, nil
}

func (p *PPK2Profiler) send(cmd map[string]interface{}) (map[string]interface{}, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.conn == nil {
		return nil, fmt.Errorf("not connected")
	}

	if err := p.conn.WriteJSON(cmd); err != nil {
		return nil, fmt.Errorf("write: %w", err)
	}

	var resp map[string]interface{}
	if err := p.conn.ReadJSON(&resp); err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}

	if s, _ := resp["status"].(string); s == "error" {
		return resp, fmt.Errorf("%v", resp["error"])
	}
	return resp, nil
}

type ppk2Dump struct {
	Samples    []float64        `json:"samples"`
	Flags      []ppk2DumpFlag   `json:"flags"`
	DurationS  float64          `json:"duration_s"`
	SampleRate int              `json:"sample_rate"`
}

type ppk2DumpFlag struct {
	Name        string `json:"name"`
	SampleIndex int    `json:"sample_index"`
}

func computePowerStats(dumpPath, csvPath string) (*PowerSamples, error) {
	data, err := os.ReadFile(dumpPath)
	if err != nil {
		return nil, fmt.Errorf("read dump: %w", err)
	}

	var dump ppk2Dump
	if err := json.Unmarshal(data, &dump); err != nil {
		return nil, fmt.Errorf("parse dump: %w", err)
	}

	// Find the "measure" flag region
	startIdx := 0
	endIdx := len(dump.Samples)
	for i, f := range dump.Flags {
		if f.Name == "measure" {
			startIdx = f.SampleIndex
			if i+1 < len(dump.Flags) {
				endIdx = dump.Flags[i+1].SampleIndex
			}
			break
		}
	}

	region := dump.Samples[startIdx:endIdx]

	// Write raw CSV if path provided
	if csvPath != "" {
		rate := dump.SampleRate
		if rate <= 0 {
			rate = 100000
		}
		f, err := os.Create(csvPath)
		if err != nil {
			return nil, fmt.Errorf("create csv: %w", err)
		}
		fmt.Fprintf(f, "Timestamp(us),Current(uA)\n")
		for i, s := range region {
			fmt.Fprintf(f, "%.2f,%.3f\n", float64(i)*1e6/float64(rate), s)
		}
		f.Close()
	}

	var pos []float64
	for _, s := range region {
		if s > 0 && s <= 100000 {
			pos = append(pos, s)
		}
	}

	if len(pos) == 0 {
		return &PowerSamples{}, nil
	}

	sort.Float64s(pos)
	n := len(pos)

	sum := 0.0
	for _, v := range pos {
		sum += v
	}
	mean := sum / float64(n)

	var variance float64
	for _, v := range pos {
		d := v - mean
		variance += d * d
	}
	stdev := math.Sqrt(variance / float64(n))

	return &PowerSamples{
		Count:    n,
		MeanUA:   mean,
		MedianUA: pos[n/2],
		MinUA:    pos[0],
		MaxUA:    pos[n-1],
		StdevUA:  stdev,
		P5UA:     pos[int(float64(n)*0.05)],
		P95UA:    pos[int(float64(n)*0.95)],
		P99UA:    pos[min(int(float64(n)*0.99), n-1)],
	}, nil
}
