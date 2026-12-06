package station

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// BuildSystemTestTree constructs the system test as a TestNode tree.
func BuildSystemTestTree(st *NativeSystemTest) *TestNode {
	// var ledBaselinePath string  // disabled with LED tests

	return &TestNode{
		ID:   "system",
		Name: "System Test",
		Setup: func(nc *NodeCtx) error {
			os.MkdirAll(st.runDir, 0755)

			st.speechWAV = findSpeechWAV()

			fmt.Println("=" + strings.Repeat("=", 59))
			fmt.Println("System Test Run (Go native — TestNode)")
			if len(nc.RunCtx.OnlyGroups) > 0 {
				fmt.Printf("  --only: %s\n", strings.Join(nc.RunCtx.OnlyGroups, ","))
			}
			if len(nc.RunCtx.SkipGroups) > 0 {
				fmt.Printf("  --skip: %s\n", strings.Join(nc.RunCtx.SkipGroups, ","))
			}
			fmt.Println("=" + strings.Repeat("=", 59))
			return nil
		},
		Teardown: func(nc *NodeCtx) {
			if st.conn != nil {
				st.conn.Disconnect()
				st.conn = nil
			}
			st.meta["fw_version"] = st.fwVersion
		},
		Children: []*TestNode{
			// Boot Log
			{
				ID:   "boot_log",
				Name: "Boot Log",
				Run:  func(nc *NodeCtx) { st.testBootLog(nc.RunCtx) },
			},

			// BLE Tests — device prep is Setup, then BLE connect/DIS/etc as children
			{
				ID:   "ble_tests",
				Name: "BLE Tests",
				Setup: func(nc *NodeCtx) error {
					fmt.Println("\n  Resetting device for BLE test...")
					ctx := nc.RunCtx

					EnsureBluetoothOn()

					if ctx.ProbeSerial != "" {
						RunNrfjprog("--reset", "-f", "NRF53", "--snr", ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
						KillJLink()
					}
					time.Sleep(2 * time.Second)

					fmt.Println("  Waiting for device boot (up to 10s)...")
					bootDeadline := time.Now().Add(10 * time.Second)
					for time.Now().Before(bootDeadline) {
						time.Sleep(1 * time.Second)
						if st.ble != nil {
							if devs, err := st.ble.Scan(context.Background(), 2); err == nil && len(devs) > 0 {
								for _, d := range devs {
									if strings.Contains(d.Name, "Omi") || strings.Contains(d.Name, "Friend") {
										fmt.Printf("  Device advertising after %.0fs\n", time.Since(bootDeadline.Add(-10*time.Second)).Seconds())
										goto prepDone
									}
								}
							}
						}
					}
					fmt.Println("  Boot timeout — proceeding anyway")
				prepDone:

					if !st.isNativeBLE() {
						fmt.Println("  Ensuring Android BLE is enabled...")
						st.adbCmd("shell", "cmd", "bluetooth_manager", "enable").Run()
						time.Sleep(1 * time.Second)

						if st.ctx.Instruments.CompanionPhone != "" {
							fmt.Println("  Restarting companion app for fresh BLE stack...")
							StopCompanionApp(st.ctx.Instruments.CompanionPhone)
							time.Sleep(1 * time.Second)
							if err := EnsureCompanionApp(st.ctx.Instruments.CompanionPhone); err != nil {
								fmt.Printf("  WARNING: companion restart failed: %v\n", err)
							}
							st.stopLogcat = StartCompanionLogCapture(st.ctx.Instruments.CompanionPhone)
						}

						if ctx.ProbeSerial != "" {
							fmt.Println("  Resetting device before BLE scan...")
							RunNrfjprog("--reset", "-f", "NRF53", "--snr", ctx.ProbeSerial, "--coprocessor", "CP_APPLICATION")
							KillJLink()
							time.Sleep(3 * time.Second)
						}
					}
					return nil
				},
				Children: []*TestNode{
					BLEConnectNode(st),
					DISNode(st),
					TimeSyncNode(st),
					BatteryNode(st),
				},
			},

			// Reference speech transcription (needed for WER comparison)
			{
				ID:   "ref_transcribe",
				Name: "Reference Transcription",
				Tag:  "audio_online",
				Run:  func(nc *NodeCtx) { st.testRefTranscribe() },
			},

			// Online Audio — group with Setup (capture+decode), 5 child steps
			OnlineAudioNode(st),

			// Offline Audio Path
			{
				ID:   "offline_group",
				Name: "Offline Audio Path",
				Tag:  "audio_offline",
				Children: []*TestNode{
					{
						ID:   "offline_storage_prep",
						Name: "Offline Storage Prep",
						Run: func(nc *NodeCtx) {
							st.testOfflineStoragePrep()
						},
					},
					// Offline recording sub-group: disconnect is Setup, recording + reconnect are children
					{
						ID:   "offline_capture",
						Name: "Offline Capture",
						Setup: func(nc *NodeCtx) error {
							fmt.Println("\n  Full BLE disconnect...")
							if st.conn != nil {
								st.conn.Disconnect()
								st.conn = nil
							}
							if st.isNativeBLE() {
								st.ble.Close()
							} else if st.ctx.Instruments.CompanionPhone != "" {
								StopCompanionApp(st.ctx.Instruments.CompanionPhone)
							}
							fmt.Println("  BLE disconnected — device records offline to ring buffer")
							return nil
						},
						Children: []*TestNode{
							{
								ID:   "offline_recording",
								Name: "Offline Recording",
								Run: func(nc *NodeCtx) {
									st.testOfflineRecording()
								},
							},
							{
								ID:   "ble_reconnect",
								Name: "BLE Reconnect",
								Run: func(nc *NodeCtx) {
									st.testBLEReconnect()
								},
							},
						},
					},
					// Offline Audio Sync — group with Setup (sync+decode+transcribe), 3 child steps
					OfflineAudioSyncNode(st),
				},
			},
		},
	}
}

// RunNativeSystemTestTree executes the system test suite using the TestNode tree.
func RunNativeSystemTestTree(ctx *RunContext) ([]TestResult, map[string]string, error) {
	fwVer := ctx.FWVersion
	if fwVer == "" {
		fwVer = Version
	}
	nc := NewNodeCtx(ctx)

	st := &NativeSystemTest{
		ctx:        ctx,
		runDir:     ctx.RunDir,
		ble:        ctx.Instruments.BLE,
		audio:      ctx.Instruments.Audio,
		camera:     ctx.Instruments.Camera,
		programmer: ctx.Instruments.Programmer,
		fwVersion:  fwVer,
		meta:       map[string]string{},
		nc:         nc,
	}

	tree := BuildSystemTestTree(st)
	nr := Walk(tree, nc)

	if st.stopLogcat != nil {
		st.stopLogcat()
	}

	passed, failed, skipped := Summarize(nc.Results)
	fmt.Printf("\nTestNode tree: %dP/%dF/%dS (verdict: %s, %s)\n",
		passed, failed, skipped, nr.Verdict, nr.Duration.Truncate(time.Millisecond))

	return nc.Results, st.meta, nil
}
