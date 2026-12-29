#!/bin/sh
# kcd entrypoint — fixes volume ownership and creates default config.

if [ "$(id -u)" = "0" ]; then
    for d in /config /state /data /run; do
        [ "$(stat -c %u "$d")" = "0" ] && chown -R 65534:65534 "$d" 2>/dev/null || true
    done
fi

if [ ! -f /config/kcd/kcd.toml ]; then
    mkdir -p /config/kcd
    cat > /config/kcd/kcd.toml << 'EOF'
log_level = "info"

[plugins]
battery = true
notification = false
mpris = false
systemvolume = false
mousepad = false
EOF
fi

# Drop privileges before exec: files the daemon creates (certificates,
# devices.json, the IPC socket) must be owned by the runtime user, not
# root. When already running as that user (the image default), skip.
if [ "$(id -u)" = "0" ]; then
    exec su-exec 65534:65534 /usr/bin/kcd "$@"
fi
exec /usr/bin/kcd "$@"
