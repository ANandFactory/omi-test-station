#!/bin/bash
# Quick offline storage test — verifies SD card probe via companion BLE
# Tests: fresh BLE connect → read features → probe SD → list files
set -e
cd "$(dirname "$0")"

echo "=== Quick Offline Storage Test ==="

# Ensure BLE is on
blueutil --power 1
adb shell "cmd bluetooth_manager enable" 2>/dev/null
sleep 3

# Restart companion fresh
echo "[1] Restarting companion app..."
adb shell "am force-stop com.anandfactory.omi" 2>/dev/null
sleep 1
adb shell "am start -n com.anandfactory.omi/.MainActivity" 2>/dev/null
adb forward tcp:8585 tcp:8585 2>/dev/null
sleep 3
curl -sf http://localhost:8585/health | python3 -c "import sys,json; d=json.load(sys.stdin); print(f'  Companion v{d[\"version\"]} OK')"

echo "[2] Scanning for device..."
SCAN=$(curl -sf "http://localhost:8585/ble/scan?timeout=10")
ADDR=$(echo "$SCAN" | python3 -c "import sys,json; devs=json.load(sys.stdin); print(next(d['address'] for d in devs if d.get('name')=='Omi'))" 2>/dev/null)
if [ -z "$ADDR" ]; then
    echo "  FAIL: No Omi device found"
    exit 1
fi
echo "  Found: $ADDR"

echo "[3] Connecting..."
CONN=$(curl -sf -X POST -H 'Content-Type: application/json' -d "{\"address\":\"$ADDR\"}" http://localhost:8585/ble/connect)
MTU=$(echo "$CONN" | python3 -c "import sys,json; print(json.load(sys.stdin).get('mtu',23))")
echo "  Connected (MTU=$MTU)"

echo "[4] Reading features characteristic..."
# Features UUID: 19b10001-e8f2-537e-4f6c-d104768a1214
FEAT=$(curl -sf -X POST -H 'Content-Type: application/json' \
    -d '{"handle":"default","uuid":"19b10001-e8f2-537e-4f6c-d104768a1214"}' \
    http://localhost:8585/ble/read)
echo "  Features: $FEAT"

echo "[5] Writing storage CMD_STOP_SYNC..."
# Storage write UUID: 00000001-2751-5baa-5c40-5c4f4e49544f
STOP_SYNC=$(python3 -c "import base64; print(base64.b64encode(bytes([0x04])).decode())")
WRITE_RESULT=$(curl -sf -X POST -H 'Content-Type: application/json' \
    -d "{\"handle\":\"default\",\"uuid\":\"00000001-2751-5baa-5c40-5c4f4e49544f\",\"data\":\"$STOP_SYNC\"}" \
    http://localhost:8585/ble/write 2>&1) && echo "  Write OK" || echo "  Write FAIL: $WRITE_RESULT"

echo "[6] Reading storage status..."
# Storage read UUID: 00000002-2751-5baa-5c40-5c4f4e49544f
STATUS=$(curl -sf -X POST -H 'Content-Type: application/json' \
    -d '{"handle":"default","uuid":"00000002-2751-5baa-5c40-5c4f4e49544f"}' \
    http://localhost:8585/ble/read 2>&1) && echo "  Status: $STATUS" || echo "  Read FAIL: $STATUS"

echo "[7] Disconnecting..."
curl -sf -X POST -H 'Content-Type: application/json' -d '{"handle":"default"}' http://localhost:8585/ble/disconnect || true

echo ""
echo "=== Done ==="
