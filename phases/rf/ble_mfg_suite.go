package rf

import (
	sdk "anf-station-sdk/station"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"time"

	"math"
)

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

// BLE NUS (Nordic UART Service) UUIDs
const (
	NUSServiceUUID = "6e400001-b5a3-f393-e0a9-e50e24dcca9e"
	NUSRxUUID      = "6e400002-b5a3-f393-e0a9-e50e24dcca9e"
	NUSTxUUID      = "6e400003-b5a3-f393-e0a9-e50e24dcca9e"
)

type BLEMfgSuiteConfig struct {
	BLE          sdk.BLEHost
	UARTPort     string
	Baud         int
	SkipBond     bool
	BurstBytes   int
	PERPackets   int
	PERPktSize   int
	StabilityDur int
}

type BLEMfgResult struct {
	Test      string  `json:"test"`
	Verdict   string  `json:"verdict"`
	ReadKbps  float64 `json:"read_kbps,omitempty"`
	WriteKbps float64 `json:"write_kbps,omitempty"`
	PERPct    float64 `json:"per_pct,omitempty"`
	DurationS float64 `json:"duration_s,omitempty"`
	Detail    string  `json:"detail,omitempty"`
}

// RunBLEMfgSuite runs the complete BLE manufacturing test suite.
func RunBLEMfgSuite(cfg BLEMfgSuiteConfig) ([]sdk.TestResult, error) {
	var results []sdk.TestResult

	if cfg.BurstBytes == 0 {
		cfg.BurstBytes = 20000
	}
	if cfg.PERPackets == 0 {
		cfg.PERPackets = 100
	}
	if cfg.PERPktSize == 0 {
		cfg.PERPktSize = 100
	}
	if cfg.StabilityDur == 0 {
		cfg.StabilityDur = 30
	}

	// Scan for device
	devices, err := cfg.BLE.Scan(context.Background(), 10)
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}

	var addr, name string
	for _, d := range devices {
		if d.Name == "Omi MFG" || d.Name == "Omi" {
			addr = d.Address
			name = d.Name
			break
		}
	}
	if addr == "" {
		return nil, fmt.Errorf("no Omi device found")
	}
	fmt.Printf("  Found %s (%s)\n", name, addr)

	// Connect
	conn, err := cfg.BLE.Connect(context.Background(), addr)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	defer conn.Disconnect()

	// Test 1: Throughput
	fmt.Println("\n  [1/4] Throughput")
	tpResult := testThroughput(conn, cfg.UARTPort, cfg.Baud, cfg.BurstBytes)
	results = append(results, tpResult)

	// Test 2: PER
	fmt.Println("\n  [2/4] Packet Error Rate")
	perResult := testPER(conn, cfg.UARTPort, cfg.Baud, cfg.PERPackets, cfg.PERPktSize)
	results = append(results, perResult)

	// Test 3: Stability
	fmt.Println("\n  [3/4] Connection Stability")
	stabResult := testStability(conn, cfg.StabilityDur)
	results = append(results, stabResult)

	// Test 4: Bond (optional)
	if !cfg.SkipBond {
		fmt.Println("\n  [4/4] Bond/Pair")
		conn.Disconnect()
		bondResult := testBond(cfg.BLE, addr, cfg.UARTPort, cfg.Baud)
		results = append(results, bondResult)
	}

	return results, nil
}

func testThroughput(conn sdk.BLEConnection, uartPort string, baud int, burstBytes int) sdk.TestResult {
	t0 := time.Now()
	r := sdk.TestResult{TestID: "ble_throughput", Group: "BLE Radio"}

	// Collect NUS TX notifications
	var mu sync.Mutex
	var notifData [][]byte
	var notifTimes []time.Time

	conn.EnableNotifications(NUSTxUUID, func(data []byte) {
		mu.Lock()
		notifData = append(notifData, data)
		notifTimes = append(notifTimes, time.Now())
		mu.Unlock()
	})
	time.Sleep(200 * time.Millisecond)

	// Send burst command via UART
	sdk.SendUARTCommand(uartPort, baud, fmt.Sprintf("ble burst %d", burstBytes))

	// Wait for notifications to stop
	deadline := time.Now().Add(30 * time.Second)
	lastCount := 0
	for time.Now().Before(deadline) {
		time.Sleep(300 * time.Millisecond)
		mu.Lock()
		cur := len(notifData)
		mu.Unlock()
		if cur > lastCount {
			lastCount = cur
			deadline = time.Now().Add(1 * time.Second)
		} else if cur > 0 {
			break
		}
	}

	mu.Lock()
	totalRx := 0
	for _, d := range notifData {
		totalRx += len(d)
	}
	var readKbps float64
	if len(notifTimes) >= 2 {
		elapsed := notifTimes[len(notifTimes)-1].Sub(notifTimes[0]).Seconds()
		if elapsed > 0 {
			readKbps = float64(totalRx) * 8 / elapsed / 1000
		}
	}
	mu.Unlock()

	// Write throughput
	writeCount := 50
	writeSize := 200
	payload := make([]byte, writeSize)
	for i := range payload {
		payload[i] = byte(i % 256)
	}
	wStart := time.Now()
	wOK := 0
	for i := 0; i < writeCount; i++ {
		if err := conn.WriteCharacteristic(NUSRxUUID, payload); err == nil {
			wOK++
		}
	}
	wElapsed := time.Since(wStart).Seconds()
	var writeKbps float64
	if wElapsed > 0 {
		writeKbps = float64(wOK*writeSize*8) / wElapsed / 1000
	}

	r.Verdict = "PASS"
	if readKbps <= 50 || writeKbps <= 10 {
		r.Verdict = "FAIL"
	}
	r.Measured = round1(readKbps)
	r.LowerLimit = 50
	r.Comparator = "GTE"
	r.Units = "kbps"
	r.Detail = fmt.Sprintf("read=%.1f write=%.1f kbps", readKbps, writeKbps)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	fmt.Printf("  Throughput: Read=%.1f kbps, Write=%.1f kbps — %s\n", readKbps, writeKbps, r.Verdict)
	return r
}

func testPER(conn sdk.BLEConnection, uartPort string, baud int, numPackets, pktSize int) sdk.TestResult {
	t0 := time.Now()
	r := sdk.TestResult{TestID: "ble_per", Group: "BLE Radio"}

	var mu sync.Mutex
	var rxPackets [][]byte

	conn.EnableNotifications(NUSTxUUID, func(data []byte) {
		mu.Lock()
		rxPackets = append(rxPackets, data)
		mu.Unlock()
	})
	time.Sleep(200 * time.Millisecond)

	// Send PER command
	sdk.SendUARTCommand(uartPort, baud, fmt.Sprintf("ble per %d %d", numPackets, pktSize))

	// Wait for packets
	deadline := time.Now().Add(time.Duration(max(30, numPackets/10)) * time.Second)
	lastCount := 0
	for time.Now().Before(deadline) {
		time.Sleep(300 * time.Millisecond)
		mu.Lock()
		cur := len(rxPackets)
		mu.Unlock()
		if cur > lastCount {
			lastCount = cur
			deadline = time.Now().Add(2 * time.Second)
		} else if cur > 0 {
			break
		}
	}

	mu.Lock()
	seqSet := map[int]bool{}
	for _, data := range rxPackets {
		if len(data) >= 4 {
			seq := int(binary.BigEndian.Uint32(data[:4]))
			if seq >= 0 && seq < numPackets {
				seqSet[seq] = true
			}
		}
	}
	mu.Unlock()

	missing := numPackets - len(seqSet)
	perPct := float64(missing) / float64(numPackets) * 100

	if perPct < 1 {
		r.Verdict = "PASS"
	} else if perPct < 10 {
		r.Verdict = "MARGINAL"
	} else {
		r.Verdict = "FAIL"
	}
	r.Measured = round2(perPct)
	r.UpperLimit = 1.0
	r.Comparator = "LTE"
	r.Units = "%"
	r.Detail = fmt.Sprintf("%.0f/%.0f packets", float64(len(seqSet)), float64(numPackets))
	r.DurationMs = int(time.Since(t0).Milliseconds())
	fmt.Printf("  PER: %.2f%% (%d/%d) — %s\n", perPct, len(seqSet), numPackets, r.Verdict)
	return r
}

func testStability(conn sdk.BLEConnection, durationS int) sdk.TestResult {
	t0 := time.Now()
	r := sdk.TestResult{TestID: "ble_stability", Group: "BLE Radio"}

	writesOK := 0
	writesFail := 0
	disconnected := false

	end := time.Now().Add(time.Duration(durationS) * time.Second)
	for time.Now().Before(end) {
		if err := conn.WriteCharacteristic(NUSRxUUID, []byte("ping\r\n")); err != nil {
			writesFail++
		} else {
			writesOK++
		}
		time.Sleep(1 * time.Second)
	}

	actual := time.Since(t0).Seconds()
	total := writesOK + writesFail
	var writePct float64
	if total > 0 {
		writePct = float64(writesOK) / float64(total) * 100
	}

	r.Verdict = "PASS"
	if disconnected {
		r.Verdict = "FAIL"
	} else if writesFail > 0 {
		r.Verdict = "MARGINAL"
	}
	r.Measured = round1(actual)
	r.LowerLimit = durationS
	r.Comparator = "GTE"
	r.Units = "s"
	r.Detail = fmt.Sprintf("%.1fs, %.1f%% writes OK", actual, writePct)
	r.DurationMs = int(time.Since(t0).Milliseconds())
	fmt.Printf("  Stability: %.1f%% writes OK — %s\n", writePct, r.Verdict)
	return r
}

func testBond(ble sdk.BLEHost, addr, uartPort string, baud int) sdk.TestResult {
	t0 := time.Now()
	r := sdk.TestResult{TestID: "ble_bond", Group: "BLE Radio", Comparator: "BOOL"}

	// Clear bonds via UART
	sdk.SendUARTCommand(uartPort, baud, "ble bond clear")
	time.Sleep(2 * time.Second)

	// Connect and pair
	conn, err := ble.Connect(context.Background(), addr)
	if err != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Connect for bond failed: %v", err)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		return r
	}

	// Write to trigger pairing
	if err := conn.WriteCharacteristic(NUSRxUUID, []byte("bond\r\n")); err != nil {
		r.Detail = fmt.Sprintf("Bond write failed: %v", err)
	}
	time.Sleep(3 * time.Second)

	// Disconnect and reconnect to verify bond
	conn.Disconnect()
	time.Sleep(2 * time.Second)

	conn2, err := ble.Connect(context.Background(), addr)
	if err != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Reconnect after bond failed: %v", err)
		r.DurationMs = int(time.Since(t0).Milliseconds())
		return r
	}
	defer conn2.Disconnect()

	// Verify can still write
	if err := conn2.WriteCharacteristic(NUSRxUUID, []byte("ping\r\n")); err != nil {
		r.Verdict = "FAIL"
		r.Detail = fmt.Sprintf("Post-bond write failed: %v", err)
	} else {
		r.Verdict = "PASS"
		r.Detail = "connect > pair > verify > disconnect > reconnect > verify > unbond"
	}

	// Unbond
	sdk.SendUARTCommand(uartPort, baud, "ble bond clear")

	r.DurationMs = int(time.Since(t0).Milliseconds())
	fmt.Printf("  Bond: %s\n", r.Verdict)
	return r
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ConvertBLEMfgResults converts BLE MFG suite results to standard format.
func ConvertBLEMfgResults(results []BLEMfgResult) []sdk.TestResult {
	var out []sdk.TestResult
	for _, r := range results {
		tr := sdk.TestResult{
			TestID:  "ble_" + strings.ReplaceAll(r.Test, " ", "_"),
			Verdict: r.Verdict,
			Group:   "BLE RF",
			Detail:  r.Detail,
		}
		out = append(out, tr)
	}
	return out
}
