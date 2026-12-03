#!/bin/bash
# kcd-waybar.sh — Lightweight Waybar custom module for the kcd daemon.
#
# Requires: jq, and one of: socat, ncat, OpenBSD nc, or the kcd CLI on PATH.
# Connects directly to the daemon Unix socket via the lightest tool
# available, then feeds events into an in-process while-loop (no subshell).
#
# Install:
#   mkdir -p ~/.config/waybar/scripts
#   cp kcd-waybar.sh  ~/.config/waybar/scripts/
#   chmod +x           ~/.config/waybar/scripts/kcd-waybar.sh
#
# Waybar config (~/.config/waybar/config.jsonc):
#   "custom/kcd": {
#       "exec": "~/.config/waybar/scripts/kcd-waybar.sh",
#       "return-type": "json",
#   }

STREAM_FD=""
STREAM_PID=""

cleanup_stream() {
    if [ -n "$STREAM_PID" ]; then
        kill "$STREAM_PID" 2>/dev/null || true
        wait "$STREAM_PID" 2>/dev/null || true
        STREAM_PID=""
    fi
}

trap 'exit 0' INT TERM
trap cleanup_stream EXIT

CHARGE=0
CHARGING="false"
TITLE=""
ARTIST=""
CONNECTED="false"
PRIMARY_ID=""
LAST_OUTPUT=""
declare -A DEVICE_NAME DEVICE_STATE DEVICE_CONNECTED DEVICE_CHARGE DEVICE_CHARGING DEVICE_TITLE DEVICE_ARTIST

# Nerd Font icons (Font Awesome codepoints) — $'...' required for \u
ICON_OFF=$'\uf127'          # unlink
ICON_CHARGING=$'\uf0e7'     # bolt
ICON_BAT100=$'\uf240'       # battery-full
ICON_BAT75=$'\uf241'        # battery-three-quarters
ICON_BAT50=$'\uf242'        # battery-half
ICON_BAT25=$'\uf243'        # battery-quarter
ICON_BAT0=$'\uf244'         # battery-empty
ICON_PLAY=$'\uf04b'         # play
NL=$'\n'

render() {
    if [ "$CONNECTED" != "true" ]; then
        local output
        output=$(jq -n -c -M \
            --arg text "$ICON_OFF" \
            --arg tooltip "Disconnected" \
            --arg class "kcd-disconnected" \
            --argjson percentage 0 \
            '{text: $text, tooltip: $tooltip, class: $class, percentage: $percentage}')
        if [ "$output" != "$LAST_OUTPUT" ]; then printf '%s\n' "$output"; LAST_OUTPUT="$output"; fi
        return
    fi

    local icon="$ICON_BAT100"
    local css="kcd-connected"

    if [ "$CHARGING" = "true" ]; then
        icon="$ICON_CHARGING"
        css="kcd-charging"
    elif [ "$CHARGE" -lt 20 ]; then
        icon="$ICON_BAT0"
        css="kcd-low"
    elif [ "$CHARGE" -lt 40 ]; then
        icon="$ICON_BAT25"
    elif [ "$CHARGE" -lt 60 ]; then
        icon="$ICON_BAT50"
    elif [ "$CHARGE" -lt 80 ]; then
        icon="$ICON_BAT75"
    fi

    local tooltip="Battery: ${CHARGE}%"
    if [ -n "$TITLE" ]; then
        if [ -n "$ARTIST" ]; then
            tooltip="${tooltip}${NL}${ICON_PLAY} ${TITLE} - ${ARTIST}"
        else
            tooltip="${tooltip}${NL}${ICON_PLAY} ${TITLE}"
        fi
    fi

    local output
    output=$(jq -n -c -M \
        --arg text "${icon} ${CHARGE}%" \
        --arg tooltip "$tooltip" \
        --arg css "$css" \
        --argjson percentage "$CHARGE" \
        '{text: $text, tooltip: $tooltip, class: $css, percentage: $percentage}')
    if [ "$output" != "$LAST_OUTPUT" ]; then printf '%s\n' "$output"; LAST_OUTPUT="$output"; fi
}

refresh_primary() {
    local id best=""
    for id in "${!DEVICE_NAME[@]}"; do
        [ "${DEVICE_STATE[$id]}" = "PAIRED" ] && [ "${DEVICE_CONNECTED[$id]:-false}" = "true" ] || continue
        if [ -z "$best" ] || [[ "${DEVICE_NAME[$id]}" < "${DEVICE_NAME[$best]}" ]] || \
           { [ "${DEVICE_NAME[$id]}" = "${DEVICE_NAME[$best]}" ] && [[ "$id" < "$best" ]]; }; then best="$id"; fi
    done
    PRIMARY_ID="$best"
    CONNECTED="false"
    CHARGE=0
    CHARGING="false"
    TITLE=""
    ARTIST=""
    if [ -n "$best" ]; then
        CONNECTED="true"
        CHARGE="${DEVICE_CHARGE[$best]:-0}"
        CHARGING="${DEVICE_CHARGING[$best]:-false}"
        TITLE="${DEVICE_TITLE[$best]:-}"
        ARTIST="${DEVICE_ARTIST[$best]:-}"
    fi
}

valid_device_id() {
    [[ "$1" =~ ^[A-Za-z0-9_-]+$ ]]
}

handle_event() {
    local event="$1"
    local type
    type=$(echo "$event" | jq -r '.type')
    local id
    id=$(echo "$event" | jq -r '.deviceId // empty')
    if [ "$type" != "state.snapshot" ]; then valid_device_id "$id" || return; fi

    case "$type" in
        "state.snapshot")
            DEVICE_NAME=(); DEVICE_STATE=(); DEVICE_CONNECTED=(); DEVICE_CHARGE=(); DEVICE_CHARGING=(); DEVICE_TITLE=(); DEVICE_ARTIST=()
            while IFS= read -r device; do
                [ -n "$device" ] || continue
                id=$(jq -r '.id' <<< "$device")
                valid_device_id "$id" || continue
                DEVICE_NAME[$id]=$(jq -r '.name // .id' <<< "$device")
                DEVICE_STATE[$id]=$(jq -r '.state' <<< "$device")
                DEVICE_CONNECTED[$id]=$(jq -r '.connected // false' <<< "$device")
                DEVICE_CHARGE[$id]=$(jq -r '.battery.charge // 0' <<< "$device")
                DEVICE_CHARGING[$id]=$(jq -r '.battery.charging // false' <<< "$device")
                DEVICE_TITLE[$id]=$(jq -r '.media.title // empty' <<< "$device")
                DEVICE_ARTIST[$id]=$(jq -r '.media.artist // empty' <<< "$device")
            done < <(jq -c '.payload.devices[]?' <<< "$event")
            ;;
        "device.connected")
            DEVICE_STATE[$id]="${DEVICE_STATE[$id]:-PAIRED}"
            DEVICE_CONNECTED[$id]="true"
            ;;
        "device.disconnected")
            DEVICE_CONNECTED[$id]="false"
            ;;
        "battery.update")
            DEVICE_CHARGE[$id]=$(echo "$event" | jq -r '.payload.charge // 0')
            DEVICE_CHARGING[$id]=$(echo "$event" | jq -r '.payload.charging // false')
            DEVICE_CONNECTED[$id]="true"
            ;;
        "mpris.update")
            PLAYING=$(echo "$event" | jq -r '.payload.isPlaying // false')
            if [ "$PLAYING" = "true" ]; then
                DEVICE_TITLE[$id]=$(echo "$event" | jq -r '.payload.title // empty')
                DEVICE_ARTIST[$id]=$(echo "$event" | jq -r '.payload.artist // empty')
            else
                DEVICE_TITLE[$id]=""
                DEVICE_ARTIST[$id]=""
            fi
            ;;
    esac

    refresh_primary
    render
}

# ---- Initial render before any event ----
render

# ---- Event source with auto-reconnect ----
# Each connection delivers an ack line followed by newline-delimited JSON events.
# When the connection drops (daemon restart, network blip), we reconnect after
# a short delay and clear stale state.

SOCKET="${KCD_SOCKET:-${XDG_RUNTIME_DIR:-/run/user/$(id -u)}/kcd/kcd.sock}"
PAYLOAD='{"cmd":"watch","payload":{"events":["device.connected","device.disconnected","battery.update","mpris.update"]}}'

reconnect_delay() {
    sleep 1
}

connect_and_stream() {
    [[ -S "$SOCKET" ]] || return 1

    if command -v socat >/dev/null 2>&1; then
        # socat — ~1 MB
        exec socat STDIO,ignoreeof "UNIX-CONNECT:$SOCKET" <<< "$PAYLOAD" 2>/dev/null
    elif command -v ncat >/dev/null 2>&1; then
        # Ncat keeps the read side open after stdin reaches EOF.
        exec ncat --no-shutdown -U "$SOCKET" <<< "$PAYLOAD" 2>/dev/null
    elif command -v nc >/dev/null 2>&1 && nc -h 2>&1 | grep -qi 'openbsd'; then
        # OpenBSD netcat half-closes stdin while retaining the socket read side.
        exec nc -U "$SOCKET" <<< "$PAYLOAD" 2>/dev/null
    elif command -v kcd >/dev/null 2>&1; then
        # kcd watch — ~10 MB fallback
        exec kcd watch --json \
            -e device.connected \
            -e device.disconnected \
            -e battery.update \
            -e mpris.update 2>/dev/null
        return $?
    fi
    return 1
}

while true; do
    # Clear stale state before each connect attempt
    TITLE=""
    ARTIST=""
    DEVICE_CONNECTED=()
    refresh_primary
    CONNECTED="false"
    render

    exec {STREAM_FD}< <(connect_and_stream)
    STREAM_PID=$!
    IFS= read -r -u "$STREAM_FD" _ || true
    while IFS= read -r -u "$STREAM_FD" event; do
        handle_event "$event"
    done
    exec {STREAM_FD}<&-
    cleanup_stream

    # Connection dropped — clear stale state immediately
    TITLE=""
    ARTIST=""
    CONNECTED="false"
    render

    reconnect_delay
done
