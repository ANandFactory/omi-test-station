#!/bin/bash
# Focused offline audio path test.
#
# Tests the complete offline recording → sync pipeline:
#   1. Connect BLE, sync time, clear SD ring
#   2. Start playing audio (keeps AAD awake)
#   3. Disconnect BLE while audio is playing
#   4. Continue audio for 15s (device records to SD)
#   5. Stop audio, wait for SD flush
#   6. Reconnect BLE
#   7. Read ring info → verify packets > 0
#   8. Sync ring data → decode Opus → measure duration
#
# Root cause of flaky test: T5838 AAD enters hardware sleep after 10s
# silence (CONFIG_OMI_VAD_HOLD_MS=10000). When !is_connected, AAD sleep
# powers OFF the SD card (sd_request_power(false)). On wake, SD remount
# takes 1-5s → audio lost. Fix: keep audio playing during disconnect so
# AAD never sleeps.

set -euo pipefail
cd "$(dirname "$0")"

SCRIPT_DIR="phases/system/embed/scripts"
AUDIO_DIR="$SCRIPT_DIR/audio"
SPEECH_WAV="$AUDIO_DIR/conv_speech_30s.wav"

if [ ! -f "$SPEECH_WAV" ]; then
    SPEECH_WAV="$AUDIO_DIR/conv_speech_15s.wav"
fi
if [ ! -f "$SPEECH_WAV" ]; then
    SPEECH_WAV="$AUDIO_DIR/conv_speech_10s.wav"
fi
if [ ! -f "$SPEECH_WAV" ]; then
    echo "ERROR: No speech WAV found in $AUDIO_DIR"
    exit 1
fi

echo "=== Offline Audio Path Test ==="
echo "  Speech WAV: $SPEECH_WAV"
echo ""

# Run the Python test with the extracted workspace
exec python3 -I test_offline_audio.py "$SPEECH_WAV" "$@"
