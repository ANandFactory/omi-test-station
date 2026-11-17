#!/bin/bash
# Standalone online audio stream test.
#
# Tests: BLE connect → subscribe audio → play WAV → AAD wake gate →
# capture 10s → decode Opus → Deepgram STT → keyword match + WER
#
# AAD wake gate: waits for the first BLE audio frame before starting
# the timed capture window. Without this, the mic may be in AAD
# hardware sleep and the first seconds of capture are silent.

set -euo pipefail
cd "$(dirname "$0")"

SCRIPT_DIR="phases/system/embed/scripts"
AUDIO_DIR="$SCRIPT_DIR/audio"
SPEECH_WAV="$AUDIO_DIR/conv_speech_30s.wav"

if [ ! -f "$SPEECH_WAV" ]; then
    SPEECH_WAV="$AUDIO_DIR/conv_speech_10s.wav"
fi
if [ ! -f "$SPEECH_WAV" ]; then
    echo "ERROR: No speech WAV found in $AUDIO_DIR"
    exit 1
fi

REPEAT="${1:-1}"

echo "=== Online Audio Stream Test ==="
echo "  Speech WAV: $SPEECH_WAV"
echo "  Repeat: ${REPEAT}x"
echo ""

# Set speaker output
SwitchAudioSource -s "Mac mini Speakers" 2>/dev/null || true
osascript -e "set volume output volume 85" 2>/dev/null || true

# Ensure ADB forward for companion
adb forward tcp:8585 tcp:8585 2>/dev/null || true

exec python3 -I test_online_audio.py "$SPEECH_WAV" --repeat "$REPEAT"
