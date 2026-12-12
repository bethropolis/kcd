#!/usr/bin/env bash
# M2 bridge-lifecycle experiments for the Mac-side new-Bridge SDP hang.
# Restart KDE Connect on the phone and wait ~45 s before invoking; this
# script then cycles the Mac radio and runs exactly one experiment.
#
# Usage: KCD_BT_HW_ADDRESS=AA:BB:CC:DD:EE:FF ./run_bridge_lifecycle.sh (a|b|c|d)
#   a  clean process exit, then a second process dials
#   b  SIGKILL during a held session, then a second process dials
#   c  closeConnection before the first dial of a fresh Bridge
#   d  a Bridge closed without dialing, then a second Bridge dials
set -uo pipefail

variant="${1:?usage: run_bridge_lifecycle.sh (a|b|c|d)}"
address="${KCD_BT_HW_ADDRESS:?set KCD_BT_HW_ADDRESS to the paired phone address}"
export KCD_BT_HW=1 KCD_BT_HW_ADDRESS="$address" KCD_BT_HW_DEBUG=1

command -v blueutil >/dev/null || { echo "blueutil is required (brew install blueutil)" >&2; exit 1; }

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
echo "building hardware test binary..."
go test -c -o "$tmp/kcd-bt.test" ./internal/bluetooth || exit 1

echo "cycling the Mac Bluetooth radio..."
blueutil --power 0
sleep 3
blueutil --power 1
sleep 8

run_exchange() {
  echo "--- process: TestHardwareProtocolExchange"
  "$tmp/kcd-bt.test" -test.run TestHardwareProtocolExchange -test.v 2>&1 \
    | grep -E 'Dial succeeded|Dial failed|peer identity|PASS|FAIL' | head -6
  echo "exit=${PIPESTATUS[0]}"
}

case "$variant" in
  a)
    run_exchange
    run_exchange
    ;;
  b)
    echo "--- process A: hold session (will be SIGKILLed)"
    KCD_BT_HW_HOLD=1 "$tmp/kcd-bt.test" -test.run TestHardwareHoldSession -test.v \
      >"$tmp/hold.log" 2>&1 &
    hold_pid=$!
    for _ in $(seq 1 60); do
      grep -q SESSION_HELD "$tmp/hold.log" && break
      kill -0 "$hold_pid" 2>/dev/null || break
      sleep 2
    done
    if grep -q SESSION_HELD "$tmp/hold.log"; then
      echo "session held; sending SIGKILL to pid $hold_pid"
      kill -9 "$hold_pid"
    else
      echo "hold session never reached SESSION_HELD; log tail:"
      tail -5 "$tmp/hold.log"
      kill "$hold_pid" 2>/dev/null
    fi
    wait "$hold_pid" 2>/dev/null
    echo "process A done; process B dials:"
    run_exchange
    ;;
  c)
    KCD_BT_HW_LIFECYCLE=1 "$tmp/kcd-bt.test" -test.run TestHardwareTeardownBeforeDial -test.v 2>&1 \
      | grep -E 'teardown before dial|dial after|PASS|FAIL' | head -8
    ;;
  d)
    KCD_BT_HW_LIFECYCLE=1 "$tmp/kcd-bt.test" -test.run TestHardwareBridgeCloseWithoutDial -test.v 2>&1 \
      | grep -E 'first bridge|second bridge dial|dial SDP|sdp complete|run loop shutdown|Dial failed|isConnected|PASS|FAIL' | head -14
    ;;
  dretry)
    KCD_BT_HW_LIFECYCLE=1 "$tmp/kcd-bt.test" -test.run TestHardwareBridgeCloseDialRetry -test.v 2>&1 \
      | grep -E 'first bridge|attempt=|self-healed|sdp complete|Dial failed|PASS|FAIL' | head -14
    ;;
  e)
    KCD_BT_HW_LIFECYCLE=1 "$tmp/kcd-bt.test" -test.run TestHardwareBridgeCloseDialWaitRetry -test.v 2>&1 \
      | grep -E 'first bridge|attempt=|waiting|sdp complete|Dial failed|PASS|FAIL' | head -14
    ;;
  dslow)
    KCD_BT_HW_LIFECYCLE=1 "$tmp/kcd-bt.test" -test.run TestHardwareBridgeCloseWithoutDialSlow -test.v 2>&1 \
      | grep -E 'first bridge|second bridge dial|dial SDP|sdp complete|run loop shutdown|Dial failed|isConnected|PASS|FAIL' | head -14
    ;;
  *)
    echo "unknown variant: $variant (want a|b|c|d)" >&2
    exit 2
    ;;
esac
