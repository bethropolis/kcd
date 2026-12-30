#!/bin/sh
# kcd entrypoint — repairs volume ownership, creates default config, and
# drops privileges before exec'ing the daemon.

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

# Repair volume ownership before dropping privileges: named volumes created
# by earlier images may contain root-owned files (certificates, devices.json)
# that the unprivileged daemon cannot read. Bind mounts are remapped too,
# so mount a dedicated downloads directory for /data.
if [ "$(id -u)" = "0" ]; then
    for d in /config /state /data /run; do
        chown -R 65534:65534 "$d" 2>/dev/null || true
    done
fi

# Run the daemon as 65534: files it creates (certificates, devices.json, the
# IPC socket) must not be root-owned. Running as non-root already (matching
# the runtime user) skips the drop.
if [ "$(id -u)" = "0" ]; then
    exec su-exec 65534:65534 /usr/bin/kcd "$@"
fi
exec /usr/bin/kcd "$@"
