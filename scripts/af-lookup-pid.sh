#!/bin/bash
# Resolve phase name → AnandFactory program ID from versions.json
# Usage: af-lookup-pid.sh <phase>
set -euo pipefail
PHASE="$1"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
VERSIONS="$SCRIPT_DIR/../versions.json"
python3 -Ic "import sys,json; d=json.load(open('$VERSIONS')); pid=d.get('programs',{}).get('$PHASE',''); sys.exit(1) if not pid else print(pid)"
