package rf

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"omi-test-station/station"
)

//go:embed embed/merged.hex
var appHex []byte

//go:embed embed/merged_CPUNET.hex
var netHex []byte

type rfPhase struct{}

func New() station.Phase { return &rfPhase{} }

func (p *rfPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "rf",
		Name:       "RF",
		FullName:   "RF Radio Validation",
		Stage:      "rf",
		Purpose:    "RF — BLE Radio Validation",
		BinaryName: "omi-rf",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
			UART:          station.Required,
			BLE:           station.Required,
		},
		FirmwareImages: map[string][]byte{
			"app": appHex,
			"net": netHex,
		},
		EmbeddedFiles: map[string][]byte{
			"firmware/merged.hex":        appHex,
			"firmware/merged_CPUNET.hex": netHex,
		},
	}
}

type rfState struct {
	ctx      *station.RunContext
	info     station.PhaseInfo
	rawLines []string
}

func (p *rfPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	st := &rfState{ctx: ctx, info: info}

	tree := st.buildTree()
	nc := station.NewNodeCtx(ctx)
	nc.PhaseName = info.Name
	nr := station.Walk(tree, nc)

	var runErr error
	if nr.Verdict == "FAIL" {
		for _, r := range nc.Results {
			if r.Verdict == "FAIL" {
				runErr = fmt.Errorf("%s: %s", r.TestID, r.Detail)
				break
			}
		}
	}

	return &station.PhaseResult{
		Results:    nc.Results,
		RawLines:   st.rawLines,
		Meta:       nc.Meta,
		GroupOrder: []string{"RF > Setup", "RF > Verify", "RF > BLE Radio", "RF > Teardown"},
	}, runErr
}

func (st *rfState) buildTree() *station.TestNode {
	return &station.TestNode{
		ID:   "rf",
		Name: "RF",
		Setup: func(nc *station.NodeCtx) error {
			st.ctx.DetectProbeIfNeeded()
			return nil
		},
		Children: []*station.TestNode{
			{
				ID:   "preflight",
				Name: "Preflight",
				Run: func(nc *station.NodeCtx) {
					r, err := st.ctx.Preflight()
					nc.AddResult(r)
					if err != nil {
						return
					}
				},
			},
			{
				ID:   "flash",
				Name: "Flash",
				Run: func(nc *station.NodeCtx) {
					r, err := st.ctx.Flash(st.info.FirmwareImages)
					nc.AddResult(r)
					if err != nil {
						return
					}
				},
			},
			{
				ID:   "uart_resolve",
				Name: "UART Resolve",
				Run: func(nc *station.NodeCtx) {
					r, err := st.ctx.ResolveUART()
					if r.TestID != "" {
						nc.AddResult(r)
					}
					if err != nil {
						nc.AddResult(station.SetupResult("uart", "FAIL", err.Error(), 0))
						return
					}
				},
			},
			{
				ID:   "run_dir",
				Name: "Create Run Directory",
				Run: func(nc *station.NodeCtx) {
					if err := st.ctx.CreateRunDir(st.info.ID); err != nil {
						nc.AddResult(station.SetupResult("run_dir", "FAIL", err.Error(), 0))
						return
					}
					nc.RunDir = st.ctx.RunDir
					st.ctx.PrintHeader(st.info.Name, st.info.FullName)
				},
			},
			{
				ID:   "uart_test",
				Name: "UART RF Test",
				Run: func(nc *station.NodeCtx) {
					cfg := station.UARTConfig{
						Commands:  []string{"rf_test"},
						StartMark: "RF_TEST_START",
						EndPrefix: "RF_TEST_END",
					}
					rawLines, uartResults, meta, err := st.ctx.RunUARTTest(cfg)
					if err != nil {
						nc.AddResult(station.TestResult{
							TestID: "uart_test", Verdict: "FAIL",
							Detail: fmt.Sprintf("RF execution: %v", err),
						})
						return
					}
					if len(uartResults) == 0 {
						nc.AddResult(station.TestResult{
							TestID: "uart_test", Verdict: "FAIL",
							Detail: "no test results received — check UART connection and firmware",
						})
						return
					}

					st.rawLines = rawLines
					for k, v := range meta {
						nc.Meta[k] = v
					}
					for _, r := range uartResults {
						nc.AddResult(r)
					}

					if st.ctx.RunDir != "" {
						os.WriteFile(filepath.Join(st.ctx.RunDir, "rf_raw.txt"), []byte(strings.Join(rawLines, "\n")), 0644)
					}
				},
			},
			{
				ID:       "ble_suite",
				Name:     "BLE Radio Suite",
				Tag:      "ble",
				Requires: []station.Capability{station.CapBLE},
				Run: func(nc *station.NodeCtx) {
					fmt.Println("\nEnabling BLE advertising...")
					enableBLEAdvertising(st.ctx.UARTPort, st.ctx.Baud)

					fmt.Println("\n--- Host BLE Suite (throughput/PER/stability/bond) ---")
					cfg := station.BLEMfgSuiteConfig{
						BLE:          st.ctx.Instruments.BLE,
						UARTPort:     st.ctx.UARTPort,
						Baud:         st.ctx.Baud,
						BurstBytes:   20000,
						PERPackets:   1000,
						PERPktSize:   100,
						StabilityDur: 120,
						SkipBond:     false,
					}
					bleResults, err := station.RunBLEMfgSuite(cfg)
					if err != nil {
						fmt.Fprintf(os.Stderr, "  WARNING: BLE suite error: %v\n", err)
					}
					for _, r := range bleResults {
						nc.AddResult(r)
					}
				},
			},
		},
	}
}

func enableBLEAdvertising(port string, baud int) {
	if port == "" {
		return
	}
	station.SendUARTCommand(port, baud, "ble on")
}

func (p *rfPhase) Doctor() {
}
