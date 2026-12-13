#!/usr/bin/env bash
set -euo pipefail

PURGE=false
for arg in "$@"; do
  case "$arg" in
    --purge) PURGE=true ;;
    --help|-h)
      printf 'Usage: %s [--purge]\n' "$(basename "$0")"
      exit 0 ;;
    *) printf 'Unknown argument: %s\n' "$arg" >&2; exit 1 ;;
  esac
done

BIN_PATH="${HOME}/.local/bin/kcd"
PLIST_PATH="${HOME}/Library/LaunchAgents/io.github.bethropolis.kcd.plist"
LABEL="io.github.bethropolis.kcd"
CONFIG_DIR="${XDG_CONFIG_HOME:-${HOME}/.config}/kcd"
STATE_DIR="${XDG_STATE_HOME:-${HOME}/.local/state}/kcd"
UID_VALUE="$(id -u)"

launchctl bootout "gui/${UID_VALUE}/${LABEL}" 2>/dev/null || true
if [[ -f "${PLIST_PATH}" ]]; then
  rm "${PLIST_PATH}"
fi
if [[ -f "${BIN_PATH}" ]]; then
  rm "${BIN_PATH}"
fi

if [[ "${PURGE}" == true ]]; then
  rm -rf "${CONFIG_DIR}" "${STATE_DIR}" "${HOME}/Library/Caches/kcd-run" "${HOME}/Library/Logs/kcd"
fi

printf 'Removed kcd LaunchAgent and binary.\n'
if [[ "${PURGE}" == true ]]; then
  printf 'Removed kcd config, state, runtime cache, and logs.\n'
else
  printf 'Config and paired-device state were kept. Use --purge to remove them.\n'
fi
