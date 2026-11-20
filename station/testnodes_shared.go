package station

// Shared TestNode builders for reuse across phases.
// Each function returns a *TestNode that wraps existing test logic.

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

// LEDRedNode returns a step for LED red visual verification after disconnect.
func LEDRedNode(st *NativeSystemTest, baselinePath string) *TestNode {
	return &TestNode{
		ID:       "led_visual_red",
		Name:     "LED Red (disconnected)",
		Tag:      "led",
		Requires: []Capability{CapCamera},
		Run: func(nc *NodeCtx) {
			st.testLEDRed(baselinePath)
		},
	}
}
