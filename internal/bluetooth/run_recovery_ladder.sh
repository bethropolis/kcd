#!/usr/bin/env bash
# Cycles the Mac Bluetooth radio, then runs the repeat-session hardware test.
# One radio cycle gives at least one clean exchange, so the test must extract
# as many data points as possible per cycle.
#
# Usage: KCD_BT_HW_ADDRESS=AA:BB:CC:DD:EE:FF ./run_recovery_ladder.sh
set -euo pipefail

address="${KCD_BT_HW_ADDRESS:?set KCD_BT_HW_ADDRESS to the paired phone address}"
count="${KCD_BT_HW_REPEAT_COUNT:-5}"

command -v blueutil >/dev/null || { echo "blueutil is required (brew install blueutil)" >&2; exit 1; }

echo "cycling the Mac Bluetooth radio..."
blueutil --power 0
sleep 3
blueutil --power 1
sleep 8

echo "running repeat-session test: count=$count address=$address"
KCD_BT_HW=1 KCD_BT_HW_REPEAT=1 KCD_BT_HW_REPEAT_COUNT="$count" \
  go test -v -count=1 ./internal/bluetooth -run TestHardwareRepeatSessions
