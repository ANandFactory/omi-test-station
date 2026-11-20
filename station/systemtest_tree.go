package station

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// BuildSystemTestTree constructs the full system test as a TestNode tree.
// This is a 1:1 mapping of the sequential RunNativeSystemTest flow into tree form.
func BuildSystemTestTree(st *NativeSystemTest) *TestNode {
	// var ledBaselinePath string  // disabled with LED tests

	return &TestNode{
		ID:   "system",
		Name: "System Test",
		Setup: func(nc *NodeCtx) error {
			os.MkdirAll(st.runDir, 0755)

			if speechWAV := findSpeechWAV(); speechWAV != "" {
				st.refText = transcribeWAV(speechWAV)
				if st.refText != "" {
					fmt.Printf("  Reference transcription: %d words\n", len(strings.Fields(st.refText)))
				}
			}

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
			// [1/13] Boot Log
			{
				ID:   "boot_log",
				Name: "Boot Log",
				Run:  func(nc *NodeCtx) { st.testBootLog(nc.RunCtx) },
			},

			// Device reset + LED baseline + BLE setup
			{
				ID:   "device_prep",
				Name: "Device Prep",
				Run: func(nc *NodeCtx) {
					fmt.Println("\n  Resetting device for BLE test...")
					ctx := nc.RunCtx
					if ctx.JLink != "" {
						RunNrfjprog("--reset", "-f", "NRF53", "--snr", ctx.JLink, "--coprocessor", "CP_APPLICATION")
						KillJLink()
					}
					time.Sleep(3 * time.Second)

					// LED baseline capture — disabled with LED tests (see LED blocks below).
					// if st.camera != nil {
					// 	bPath := filepath.Join(st.runDir, "led_baseline.jpg")
					// 	for attempt := 0; attempt < 3; attempt++ {
					// 		if attempt > 0 {
					// 			fmt.Printf("  Baseline capture retry %d/3...\n", attempt+1)
					// 			if st.ctx.Instruments != nil {
					// 				st.ctx.Instruments.EnsureCompanion()
					// 			}
					// 			time.Sleep(2 * time.Second)
					// 		}
					// 		if frame, err := st.camera.Capture(); err == nil && len(frame.Data) > 0 {
					// 			os.WriteFile(bPath, frame.Data, 0644)
					// 			ledBaselinePath = bPath
					// 			fmt.Println("  LED baseline captured")
					// 			break
					// 		}
					// 	}
					// }
					time.Sleep(10 * time.Second)

					fmt.Println("  Ensuring Android BLE is enabled...")
					st.adbCmd("shell", "cmd", "bluetooth_manager", "enable").Run()
					time.Sleep(3 * time.Second)

					if st.ctx.Instruments.CompanionPhone != "" {
						fmt.Println("  Restarting companion app for fresh BLE stack...")
						StopCompanionApp(st.ctx.Instruments.CompanionPhone)
						time.Sleep(2 * time.Second)
						if err := EnsureCompanionApp(st.ctx.Instruments.CompanionPhone); err != nil {
							fmt.Printf("  WARNING: companion restart failed: %v\n", err)
						}
					}

					if runtime.GOOS == "darwin" {
						if blueutil, err := exec.LookPath("blueutil"); err == nil {
							fmt.Println("  Toggling macOS Bluetooth to clear CoreBluetooth cache...")
							exec.Command(blueutil, "--power", "0").Run()
							time.Sleep(2 * time.Second)
							exec.Command(blueutil, "--power", "1").Run()
							time.Sleep(3 * time.Second)
						}
					}

					if ctx.JLink != "" {
						fmt.Println("  Resetting device before BLE scan...")
						RunNrfjprog("--reset", "-f", "NRF53", "--snr", ctx.JLink, "--coprocessor", "CP_APPLICATION")
						KillJLink()
						time.Sleep(5 * time.Second)
					}
				},
			},

			// [2/13] + [3/13] BLE scan + connect + GATT (always runs)
			BLEConnectNode(st),

			// [4/13] DIS
			DISNode(st),

			// [5/13] Time Sync
			TimeSyncNode(st),

			// [6/13] Battery
			BatteryNode(st),

			// LED visual tests disabled: current Gettop fixtures lack camera mounting bracket.
			// Uncomment when fixtures have cameras installed.
			//
			// // [7/13] LED Blue
			// {
			// 	ID:       "led_blue_group",
			// 	Name:     "LED Blue Group",
			// 	Tag:      "led",
			// 	Requires: []Capability{CapCamera},
			// 	Run: func(nc *NodeCtx) {
			// 		if st.conn == nil {
			// 			fmt.Println("  BLE disconnected before LED — reconnecting...")
			// 			st.reconnect()
			// 		}
			// 		time.Sleep(5 * time.Second)
			// 		fmt.Println("\n[7/13] LED Blue (connected)")
			// 		st.testLED("led_visual_blue", "B", ledBaselinePath, "led_connected.jpg")
			//
			// 		if len(st.results) > 0 {
			// 			last := st.results[len(st.results)-1]
			// 			if last.TestID == "led_visual_blue" && last.Verdict == "FAIL" && strings.Contains(last.Detail, "Expected B") {
			// 				fmt.Println("  LED still red — retrying after 5s...")
			// 				time.Sleep(5 * time.Second)
			// 				st.results = st.results[:len(st.results)-1]
			// 				st.testLED("led_visual_blue", "B", ledBaselinePath, "led_connected_retry.jpg")
			// 			}
			// 		}
			//
			// 		st.attachFile("led_visual_blue", "led_baseline.jpg", "image/jpeg", "LED Baseline")
			// 		st.attachFileFirstOf("led_visual_blue", "image/jpeg", "LED Connected (blue)",
			// 			"led_connected_annotated.jpg", "led_connected_retry.jpg", "led_connected.jpg")
			// 	},
			// },
			//
			// // [8/13] LED Red
			// {
			// 	ID:       "led_red_group",
			// 	Name:     "LED Red Group",
			// 	Tag:      "led",
			// 	Requires: []Capability{CapCamera},
			// 	Run: func(nc *NodeCtx) {
			// 		fmt.Println("\n[8/13] LED Red (disconnect → wait → capture)")
			// 		st.testLEDRed(ledBaselinePath)
			// 		st.attachFile("led_visual_red", "led_baseline.jpg", "image/jpeg", "LED Baseline")
			// 		st.attachFileFirstOf("led_visual_red", "image/jpeg", "LED Disconnected (red)",
			// 			"led_disconnected_annotated.jpg", "led_disconnected.jpg")
			// 	},
			// },
			//
			// // Reconnect BLE after LED red disconnect
			// {
			// 	ID:   "led_ble_recover",
			// 	Name: "BLE Recover After LED",
			// 	Tag:  "led",
			// 	Run: func(nc *NodeCtx) {
			// 		if st.conn == nil {
			// 			fmt.Println("  Reconnecting BLE after LED red...")
			// 			st.reconnect()
			// 		}
			// 	},
			// },

			// [9/13] Online Audio Stream
			{
				ID:   "online_audio",
				Name: "Online Audio Stream",
				Tag:  "audio_online",
				Run: func(nc *NodeCtx) {
					exec.Command("osascript", "-e", "set volume output volume 100").Run()
					fmt.Println("\n[9/13] Online Audio Stream (BLE)")
					st.testBLEAudioStream()
					st.attachFile("ble_audio_stream", "ble_audio_compact.wav", "audio/wav", "BLE Audio (compact)")
				},
			},

			// [10-13/13] Offline group
			{
				ID:   "offline_group",
				Name: "Offline Audio Path",
				Tag:  "audio_offline",
				Children: []*TestNode{
					{
						ID:   "offline_storage_prep",
						Name: "Offline Storage Prep",
						Run: func(nc *NodeCtx) {
							fmt.Println("\n[10/13] Offline Storage Prep")
							st.testOfflineStoragePrep()
						},
					},
					{
						ID:   "offline_disconnect",
						Name: "AAD Wake + Radio Disconnect",
						Run: func(nc *NodeCtx) {
							exec.Command("osascript", "-e", "set volume output volume 100").Run()
							if st.audio != nil {
								toneWAV := findAADWakeTone()
								if toneWAV != "" {
									wavData, _ := os.ReadFile(toneWAV)
									if len(wavData) > 0 {
										fmt.Println("  AAD keep-alive burst (2s tone — powers on SD card)...")
										p, err := StartAudioWithInstrument(AudioPlayback{WAV: wavData, Name: "aad_wake_tone.wav"}, st.audio)
										if err == nil {
											time.Sleep(2500 * time.Millisecond)
											p.Stop()
										}
									}
								}
							}
							fmt.Println("\n  Full BLE disconnect...")
							if st.conn != nil {
								st.conn.Disconnect()
								st.conn = nil
							}
							st.adbCmd("shell", "cmd", "bluetooth_manager", "disable").Run()
							if runtime.GOOS == "darwin" {
								if blueutil, err := exec.LookPath("blueutil"); err == nil {
									exec.Command(blueutil, "--power", "0").Run()
								}
							}
							fmt.Println("  All BLE radios OFF — device now in offline recording mode")
						},
					},
					{
						ID:   "offline_recording",
						Name: "Offline Recording",
						Run: func(nc *NodeCtx) {
							exec.Command("osascript", "-e", "set volume output volume 100").Run()
							var offlinePlayer *AudioPlayer
							if st.audio != nil {
								speechWAV := findSpeechWAV()
								if speechWAV != "" {
									wavData, _ := os.ReadFile(speechWAV)
									if len(wavData) > 0 {
										fmt.Printf("  Playing %s (full 10s → SD)...\n", filepath.Base(speechWAV))
										p, err := StartAudioWithInstrument(AudioPlayback{WAV: wavData, Name: "speech.wav"}, st.audio)
										if err == nil {
											offlinePlayer = p
										}
									}
								}
							}

							fmt.Println("\n[11/13] Offline Recording")
							st.testOfflineRecording()
							if offlinePlayer != nil {
								offlinePlayer.Stop()
							}
						},
					},
					{
						ID:   "ble_reconnect",
						Name: "BLE Reconnect",
						Run: func(nc *NodeCtx) {
							fmt.Println("\n[12/13] BLE Reconnect")
							st.testBLEReconnect()
						},
					},
					{
						ID:   "offline_audio_sync",
						Name: "Offline Audio Sync",
						Run: func(nc *NodeCtx) {
							fmt.Println("\n[13/13] Offline Audio Sync")
							st.testOfflineAudioSync()
							st.attachFile("offline_audio_sync", "offline_audio.wav", "audio/wav", "Offline Audio (SD card sync)")
						},
					},
				},
			},
		},
	}
}

// RunNativeSystemTestTree executes the system test suite using the TestNode tree.
// Returns the same ([]TestResult, map[string]string, error) as RunNativeSystemTest.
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
		nodeCtx:    nc,
	}

	tree := BuildSystemTestTree(st)
	nr := Walk(tree, nc)

	passed, failed, skipped := Summarize(nc.Results)
	fmt.Printf("\nTestNode tree: %dP/%dF/%dS (verdict: %s, %s)\n",
		passed, failed, skipped, nr.Verdict, nr.Duration.Truncate(time.Millisecond))

	return st.results, st.meta, nil
}
