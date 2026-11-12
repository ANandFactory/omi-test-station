#!/bin/bash
# Resolve program ID → latest published release ID from the platform API.
# Usage: af-lookup-release.sh <program_id>
# Requires: UPLOAD_URL and AUTH_TOKEN env vars (injected by the platform builder).
# Returns empty string if API is unreachable or no published release exists.
PID="$1"
[ -z "$PID" ] && exit 0

# Derive API base from UPLOAD_URL (e.g. https://host/api/v1/upload → https://host/api/v1)
API_BASE="${UPLOAD_URL%/upload}"
[ -z "$API_BASE" ] && exit 0
[ -z "$AUTH_TOKEN" ] && exit 0

curl -sf -H "Authorization: Bearer $AUTH_TOKEN" \
  "$API_BASE/programs/$PID/releases?limit=1&status=published" 2>/dev/null \
  | python3 -Ic "import sys,json; d=json.loads(sys.stdin.read()); print(d[0]['id'] if d else '')" 2>/dev/null
