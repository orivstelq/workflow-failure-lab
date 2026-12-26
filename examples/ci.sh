#!/bin/sh
# Usage: WFLAB=/path/to/wflab examples/ci.sh scenario.json policy.json NEW_DIR
# The job preserves evidence even when the gate exits 5 or 6.
set -eu
"${WFLAB:-wflab}" campaign --seed 42 --trials 16 --shrink 32 --policy "$2" --output "$3" "$1"
