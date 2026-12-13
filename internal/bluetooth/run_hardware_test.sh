#!/bin/sh
set -eu

if [ "$#" -ne 1 ]; then
	printf '%s\n' "usage: KCD_BT_HW_ADDRESS=AA:BB:CC:DD:EE:FF $0 TestHardwareMuxVersionCredit" >&2
	exit 2
fi

test_name=$1
case "$test_name" in
	TestHardwarePassiveOpen|TestHardwareMuxVersion|TestHardwareMuxVersionCredit|TestHardwarePassiveRepeat|TestHardwareProtocolExchange|TestHardwareConnectFirst|TestHardwareAbortedExchange) ;;
	*)
		printf 'unsupported hardware test: %s\n' "$test_name" >&2
		exit 2
		;;
esac

: "${KCD_BT_HW_ADDRESS:?set KCD_BT_HW_ADDRESS to the paired phone address}"
export KCD_BT_HW=1

cat <<'REMINDER'
Clean-slate checklist before this single-test invocation:
  1. Toggle phone Bluetooth off, then on.
  2. Force-stop KDE Connect, then reopen it.
  3. Toggle Mac Bluetooth off, then on.
Run only this one test; repeat the checklist before the next invocation.
REMINDER

if [ "$test_name" = TestHardwareConnectFirst ] || [ "$test_name" = TestHardwareAbortedExchange ]; then
	exec env CGO_ENABLED=0 go test -count=1 -v -run "^${test_name}$" ./internal/bluetooth/macbridge
fi

exec env CGO_ENABLED=0 go test -count=1 -v -run "^${test_name}$" ./internal/bluetooth
