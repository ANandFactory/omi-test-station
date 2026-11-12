#!/bin/bash
# Download a pre-built binary from the platform and verify its release version.
# Usage: af-download-binary.sh <program_id> <target_os> <binary_name> <output_path> [expected_version]
# Example: af-download-binary.sh f7dc6a58-... darwin-arm64 omi-provision /tmp/out/omi-provision v2.9.0
#
# Requires env vars: UPLOAD_URL, AUTH_TOKEN, STATION_ID
# If expected_version is given, the downloaded binary's `version` output is checked.
# Returns: 0 on success, 1 on failure
set -euo pipefail

PID="$1"
TARGET="$2"
BIN_NAME="$3"
OUT_PATH="$4"
EXPECTED_VER="${5:-}"

API_BASE="${UPLOAD_URL%/upload}"
if [ -z "$API_BASE" ] || [ -z "$AUTH_TOKEN" ] || [ -z "$STATION_ID" ]; then
    echo "ERROR: UPLOAD_URL, AUTH_TOKEN, and STATION_ID must be set" >&2
    exit 1
fi

_dl=$(mktemp -d)
trap "rm -rf '$_dl'" EXIT

HTTP_CODE=$(curl -sf -w '%{http_code}' \
    -H "Authorization: Bearer $AUTH_TOKEN" \
    -o "$_dl/package.zip" \
    "$API_BASE/stations/$STATION_ID/download/$TARGET?program_id=$PID" 2>/dev/null || true)

if [ ! -f "$_dl/package.zip" ] || [ "$HTTP_CODE" != "200" ]; then
    echo "ERROR: download failed (HTTP $HTTP_CODE) for program $PID target $TARGET" >&2
    echo "  Build each sub-program first: make af-build PHASE=<phase>" >&2
    exit 1
fi

unzip -qo "$_dl/package.zip" -d "$_dl/extracted"

BIN=$(find "$_dl/extracted" -name "$BIN_NAME" -o -name "$BIN_NAME.exe" | head -1)
if [ -z "$BIN" ]; then
    echo "ERROR: $BIN_NAME not found in downloaded package for program $PID" >&2
    echo "  Contents:" >&2
    find "$_dl/extracted" -type f | sed 's/^/    /' >&2
    exit 1
fi

cp "$BIN" "$OUT_PATH"
chmod +x "$OUT_PATH"

if [ -n "$EXPECTED_VER" ]; then
    # Try executing the binary; falls back to strings search for cross-compiled binaries
    ACTUAL_VER=$("$OUT_PATH" version 2>/dev/null | head -1 || echo "")
    if [ -z "$ACTUAL_VER" ]; then
        ACTUAL_VER=$(strings "$OUT_PATH" 2>/dev/null | grep -m1 "Program:.*$BIN_NAME" || echo "")
        if [ -z "$ACTUAL_VER" ]; then
            echo "    Skipped version check (cross-compiled binary, cannot execute)"
        fi
    fi
    if [ -n "$ACTUAL_VER" ] && ! echo "$ACTUAL_VER" | grep -qF "$EXPECTED_VER"; then
        echo "ERROR: version mismatch for $BIN_NAME" >&2
        echo "  Expected: $EXPECTED_VER" >&2
        echo "  Got:      $ACTUAL_VER" >&2
        echo "  The platform's latest build doesn't match the pinned version in versions.json." >&2
        echo "  Either update mfg_bundle in versions.json or rebuild the correct release." >&2
        rm -f "$OUT_PATH"
        exit 1
    fi
    if [ -n "$ACTUAL_VER" ]; then
        echo "    Verified: $ACTUAL_VER"
    fi
fi
