#!/bin/bash
# Download a pre-built binary from the platform for a specific program + target OS.
# Usage: af-download-binary.sh <program_id> <target_os> <binary_name> <output_path>
# Example: af-download-binary.sh f7dc6a58-... darwin-arm64 omi-provision /tmp/out/omi-provision
#
# Requires env vars: UPLOAD_URL, AUTH_TOKEN, STATION_ID
# Returns: 0 on success, 1 on failure
set -euo pipefail

PID="$1"
TARGET="$2"
BIN_NAME="$3"
OUT_PATH="$4"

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
