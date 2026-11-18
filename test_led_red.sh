#!/bin/bash
# Quick LED red test — verifies device transitions to red after BLE disconnect
# Tests: BLE connect → verify blue → disconnect (with BLE isolation) → verify red
set -e
cd "$(dirname "$0")"

echo "=== Quick LED Red Test ==="

# Ensure companion running
adb shell "am force-stop com.anandfactory.omi" 2>/dev/null
sleep 1
adb shell "am start -n com.anandfactory.omi/.MainActivity" 2>/dev/null
adb forward tcp:8585 tcp:8585 2>/dev/null
sleep 3

echo "[1] Checking companion health..."
curl -sf http://localhost:8585/health | python3 -c "import sys,json; d=json.load(sys.stdin); print(f'  Companion v{d[\"version\"]} OK')"

echo "[2] Connecting to device via companion BLE..."
SCAN=$(curl -sf "http://localhost:8585/ble/scan?timeout=10")
ADDR=$(echo "$SCAN" | python3 -c "import sys,json; devs=json.load(sys.stdin); print(next(d['address'] for d in devs if d.get('name')=='Omi'))" 2>/dev/null)
if [ -z "$ADDR" ]; then
    echo "  FAIL: No Omi device found in scan"
    exit 1
fi
echo "  Found: $ADDR"

CONN=$(curl -sf -X POST -H 'Content-Type: application/json' -d "{\"address\":\"$ADDR\"}" http://localhost:8585/ble/connect)
MTU=$(echo "$CONN" | python3 -c "import sys,json; print(json.load(sys.stdin).get('mtu',23))")
echo "  Connected (MTU=$MTU)"

echo "[3] Capturing LED baseline (should be blue)..."
curl -sf "http://localhost:8585/camera/capture" -o /tmp/led_blue.jpg
echo "  Blue capture saved"

echo "[4] Disabling Android BLE (prevent companion auto-reconnect)..."
adb shell "cmd bluetooth_manager disable" 2>/dev/null

echo "[5] Disconnecting BLE..."
curl -sf -X POST -H 'Content-Type: application/json' -d '{"handle":"default"}' http://localhost:8585/ble/disconnect || true

echo "[6] Disabling macOS BLE..."
blueutil --power 0

echo "[7] Waiting 30s for advertising window to expire..."
sleep 30

echo "[8] Re-enabling macOS BLE (for camera)..."
# Camera is on Android — doesn't need macOS BLE. Just capture.

echo "[9] Capturing LED (should be red)..."
# Need Android back for camera
adb shell "cmd bluetooth_manager enable" 2>/dev/null
sleep 3
adb forward tcp:8585 tcp:8585 2>/dev/null
sleep 2

# Restart companion since we killed BLE
adb shell "am force-stop com.anandfactory.omi" 2>/dev/null
sleep 1
adb shell "am start -n com.anandfactory.omi/.MainActivity" 2>/dev/null
sleep 3

curl -sf "http://localhost:8585/camera/capture" -o /tmp/led_red.jpg
echo "  Red capture saved"

echo "[10] Re-enabling BLE..."
blueutil --power 1
adb shell "cmd bluetooth_manager enable" 2>/dev/null

echo ""
echo "=== Images saved ==="
echo "  Blue: /tmp/led_blue.jpg"
echo "  Red:  /tmp/led_red.jpg"
echo "  Inspect visually or run led-analyze binary"
ls -la /tmp/led_blue.jpg /tmp/led_red.jpg
