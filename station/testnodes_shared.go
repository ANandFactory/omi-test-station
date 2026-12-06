package station

// BLEConnectNode returns a group that scans, connects, and discovers GATT services.
// Always runs (no tag) because BLE is required infrastructure for all subsequent tests.
func BLEConnectNode(st *NativeSystemTest) *TestNode {
	return &TestNode{
		ID:       "ble_group",
		Name:     "BLE Connect",
		Requires: []Capability{CapBLE},
		Children: []*TestNode{
			{
				ID:       "ble_advertising",
				Name:     "BLE Advertising Scan",
				Requires: []Capability{CapBLE},
				Run:      func(nc *NodeCtx) { st.testBLEAdvertising() },
			},
			{
				ID:       "ble_connect",
				Name:     "BLE Connect",
				Requires: []Capability{CapBLE},
				Run:      func(nc *NodeCtx) { st.testBLEConnect() },
			},
			{
				ID:       "ble_gatt_discovery",
				Name:     "GATT Service Discovery",
				Requires: []Capability{CapBLE},
				Run:      func(nc *NodeCtx) { st.testGATTDiscovery() },
			},
		},
	}
}

// DISNode returns a step that reads Device Information Service characteristics.
func DISNode(st *NativeSystemTest) *TestNode {
	return &TestNode{
		ID:       "ble_dis",
		Name:     "Device Information Service",
		Tag:      "ble",
		Requires: []Capability{CapBLE},
		Run:      func(nc *NodeCtx) { st.testDIS() },
	}
}

// TimeSyncNode returns a step that writes/reads the time sync characteristic.
func TimeSyncNode(st *NativeSystemTest) *TestNode {
	return &TestNode{
		ID:       "ble_time_sync",
		Name:     "Time Sync",
		Tag:      "time",
		Requires: []Capability{CapBLE},
		Run:      func(nc *NodeCtx) { st.testTimeSync() },
	}
}

// BatteryNode returns a step that reads battery level.
func BatteryNode(st *NativeSystemTest) *TestNode {
	return &TestNode{
		ID:       "ble_battery",
		Name:     "Battery Level",
		Tag:      "ble",
		Requires: []Capability{CapBLE},
		Run:      func(nc *NodeCtx) { st.testBattery() },
	}
}

// OnlineAudioNode returns a group with Setup (capture+decode) and 5 single-result children.
func OnlineAudioNode(st *NativeSystemTest) *TestNode {
	return &TestNode{
		ID:   "online_audio",
		Name: "Audio Path — Online",
		Tag:  "audio_online",
		Setup: func(nc *NodeCtx) error {
			return st.captureOnlineAudio()
		},
		Children: []*TestNode{
			{
				ID:   "ble_audio_stream",
				Name: "BLE Audio Stream",
				Run: func(nc *NodeCtx) {
					st.testOnlineFrameCount()
					st.attachFile("ble_audio_stream", "ble_audio_compact.wav", "audio/wav", "BLE Audio (compact)")
				},
			},
			{
				ID:   "online_audio_activity",
				Name: "Online Audio Activity",
				Run:  func(nc *NodeCtx) { st.testOnlineAudioActivity() },
			},
			{
				ID:   "online_transcribe",
				Name: "Online Transcription",
				Run:  func(nc *NodeCtx) { st.testOnlineTranscribe() },
			},
			{
				ID:   "online_wer",
				Name: "Online WER",
				Run:  func(nc *NodeCtx) { st.testOnlineWER() },
			},
			{
				ID:   "online_keyword_match",
				Name: "Online Keyword Match",
				Run:  func(nc *NodeCtx) { st.testOnlineKeywordMatch() },
			},
		},
	}
}

// OfflineAudioSyncNode returns a group with Setup (sync+decode) and 4 single-result children.
func OfflineAudioSyncNode(st *NativeSystemTest) *TestNode {
	return &TestNode{
		ID:   "offline_audio_sync_group",
		Name: "Offline Audio Sync",
		Setup: func(nc *NodeCtx) error {
			st.testOfflineAudioSync()
			return nil
		},
		Children: []*TestNode{
			{
				ID:   "offline_audio_sync",
				Name: "Offline Audio Sync",
				Run: func(nc *NodeCtx) {
					st.testOfflineSyncFrameCount()
					st.attachFile("offline_audio_sync", "offline_audio.wav", "audio/wav", "Offline Audio (SD card sync)")
				},
			},
			{
				ID:   "offline_transcribe",
				Name: "Offline Transcription",
				Run:  func(nc *NodeCtx) { st.testOfflineTranscribe() },
			},
			{
				ID:   "offline_wer",
				Name: "Offline WER",
				Run:  func(nc *NodeCtx) { st.testOfflineWER() },
			},
			{
				ID:   "offline_keyword_match",
				Name: "Offline Keyword Match",
				Run:  func(nc *NodeCtx) { st.testOfflineKeywordMatch() },
			},
		},
	}
}

// LEDBlueNode returns a step for LED blue visual verification.
func LEDBlueNode(st *NativeSystemTest, baselinePath string) *TestNode {
	return &TestNode{
		ID:       "led_visual_blue",
		Name:     "LED Blue (connected)",
		Tag:      "led",
		Requires: []Capability{CapCamera},
		Run: func(nc *NodeCtx) {
			st.testLED("led_visual_blue", "B", baselinePath, "led_connected.jpg")
		},
	}
}
