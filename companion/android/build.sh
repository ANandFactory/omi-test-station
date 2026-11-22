#!/bin/bash
set -euo pipefail

# Build ANF Instrument APK
# Requires: Java 17+, Android SDK (ANDROID_HOME set), Gradle wrapper
#
# Usage:
#   ./build.sh              # build debug APK
#   ./build.sh install      # build + install on connected device
#   ./build.sh install -s SERIAL  # build + install on specific device

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR"

if [ -z "${ANDROID_HOME:-}" ]; then
    echo "ERROR: ANDROID_HOME not set"
    exit 1
fi

if [ -z "${JAVA_HOME:-}" ]; then
    for jdir in ~/tools/jdk-*/; do
        if [ -d "$jdir" ]; then
            export JAVA_HOME="$jdir"
            break
        fi
    done
fi

# Generate wrapper if missing
if [ ! -f gradlew ]; then
    echo "Gradle wrapper not found — download Gradle 8.5 and run 'gradle wrapper'"
    exit 1
fi

echo "Building ANF Instrument APK..."
./gradlew assembleDebug

APK="$SCRIPT_DIR/app/build/outputs/apk/debug/app-debug.apk"
echo "APK: $APK"
ls -lh "$APK"

if [ "${1:-}" = "install" ]; then
    shift
    ADB_ARGS=("$@")
    echo "Installing..."
    adb "${ADB_ARGS[@]}" install -r "$APK"

    # Grant permissions
    SERIAL_FLAG=()
    for arg in "${ADB_ARGS[@]}"; do
        SERIAL_FLAG+=("$arg")
    done

    for perm in ACCESS_FINE_LOCATION BLUETOOTH_SCAN BLUETOOTH_CONNECT CAMERA POST_NOTIFICATIONS; do
        adb "${ADB_ARGS[@]}" shell pm grant com.anandfactory.instrument "android.permission.$perm" 2>/dev/null || true
    done

    echo "Launching..."
    adb "${ADB_ARGS[@]}" shell am start -n com.anandfactory.instrument/.MainActivity
    echo "Done. Server on port 8585."
fi
