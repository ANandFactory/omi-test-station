#!/bin/bash
# Quick OTA test — verifies DFU upload + pending mark + MCUboot swap
# Requires device already running golden-base v3.0.19
set -e
cd "$(dirname "$0")"

echo "=== Quick OTA Test ==="

# Disable Android BLE (companion interferes with mcumgr)
echo "[1] Disabling Android BLE..."
adb shell "cmd bluetooth_manager disable" 2>/dev/null || true

echo "[2] Toggling macOS BLE..."
blueutil --power 0
sleep 2
blueutil --power 1
sleep 5

PEER="Omi"

echo "[3] Pre-OTA image list..."
mcumgr --conntype ble --connstring "peer_name=$PEER" -t 60 -r 3 image list 2>&1 | tee /tmp/ota_pre.txt
PRE_HASH=$(grep -A2 "slot=0" /tmp/ota_pre.txt | grep hash | head -1 | awk '{print $2}' || true)
echo "  Slot 0 hash: $PRE_HASH"

echo "[4] Uploading mock DFU..."
# Find the mock DFU bin
WORKSPACE=$(ls -dt /var/folders/*/omi-system-* 2>/dev/null | head -1)
if [ -z "$WORKSPACE" ]; then
    echo "  No workspace found — run full system test first to extract firmware"
    echo "  Checking embedded firmware dir..."
    DFU_BIN=""
else
    DFU_BIN=$(find "$WORKSPACE" -name "omi.signed.bin" -path "*/mock/*" 2>/dev/null | head -1)
fi

if [ -z "$DFU_BIN" ]; then
    echo "  FAIL: No mock DFU binary found"
    echo "  Re-enabling Android BLE..."
    adb shell "cmd bluetooth_manager enable" 2>/dev/null
    exit 1
fi
echo "  DFU: $DFU_BIN ($(du -h "$DFU_BIN" | cut -f1))"

blueutil --power 0; sleep 2; blueutil --power 1; sleep 4
time mcumgr --conntype ble --connstring "peer_name=$PEER" -t 60 -r 3 image upload "$DFU_BIN" 2>&1 | tee /tmp/ota_upload.txt

echo "[5] Settle + read slot 1..."
sleep 12
blueutil --power 0; sleep 3; blueutil --power 1; sleep 6
mcumgr --conntype ble --connstring "peer_name=$PEER" -t 60 -r 3 image list 2>&1 | tee /tmp/ota_slot1.txt
SLOT1_HASH=$(grep -A2 "slot=1" /tmp/ota_slot1.txt | grep hash | head -1 | awk '{print $2}' || true)
echo "  Slot 1 hash: $SLOT1_HASH"

if [ -z "$SLOT1_HASH" ]; then
    echo "  FAIL: No slot 1 image"
    adb shell "cmd bluetooth_manager enable" 2>/dev/null
    exit 1
fi

echo "[6] Marking pending test..."
blueutil --power 0; sleep 3; blueutil --power 1; sleep 5
mcumgr --conntype ble --connstring "peer_name=$PEER" -t 60 -r 3 image test "$SLOT1_HASH" 2>&1
echo "  Pending mark done"

echo "[7] Resetting device..."
blueutil --power 0; sleep 2; blueutil --power 1; sleep 3
mcumgr --conntype ble --connstring "peer_name=$PEER" -t 30 -r 3 reset 2>&1 || true
echo "  Reset sent, waiting 25s for MCUboot..."
sleep 25

echo "[8] Post-OTA image list..."
blueutil --power 0; sleep 3; blueutil --power 1; sleep 8
mcumgr --conntype ble --connstring "peer_name=$PEER" -t 60 -r 3 image list 2>&1 | tee /tmp/ota_post.txt
POST_HASH=$(grep -A2 "slot=0" /tmp/ota_post.txt | grep hash | head -1 | awk '{print $2}' || true)
echo "  Post slot 0 hash: $POST_HASH"

echo ""
echo "=== Result ==="
if [ -n "$PRE_HASH" ] && [ -n "$POST_HASH" ] && [ "$PRE_HASH" != "$POST_HASH" ]; then
    echo "  OTA PASS — hash changed: $PRE_HASH → $POST_HASH"
else
    echo "  OTA FAIL — hash unchanged: $PRE_HASH"
    echo "  MCUboot did not swap. Check: signing key mismatch? Image validation failure?"
fi

echo ""
echo "[9] Re-enabling Android BLE..."
adb shell "cmd bluetooth_manager enable" 2>/dev/null
echo "Done."
