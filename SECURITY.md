# Security Policy

kcd connects your computer to your phone over the local network. It can move
files, mirror notifications, read SMS, run commands you configured, and
control input and media. We take reports about it seriously.

## Reporting a vulnerability

**Please don't open a public issue, discussion or PR for a security problem.**

Report it privately through GitHub:
**[Report a vulnerability](https://github.com/bethropolis/kcd/security/advisories/new)**
(repository → *Security* → *Advisories* → *Report a vulnerability*).

Please include:

- the kcd version (`kcd --version`) and how it's installed (package, binary, source);
- which component is affected (plugin, discovery, pairing, IPC, CLI…);
- the attacker's position (see the threat model below): any host on the LAN, a paired device, or a local process;
- steps to reproduce, or a proof of concept, and the impact you expect;
- any suggested fix (optional, welcome).

What to expect:

| Step | Target |
|---|---|
| Acknowledgement | within 7 days |
| Initial assessment (valid? severity?) | within 14 days |
| Fix or mitigation for high-severity issues | as soon as practical, usually within 30 days |
| Public advisory | once a fixed release is available, crediting you unless you prefer otherwise |

kcd is a volunteer-maintained project, so these are goals, not guarantees. We'll keep you updated if something takes longer. Please give us a reasonable window to ship a fix before disclosing publicly.

## Supported versions

Security fixes go into the **latest release** and `main`. Please make sure the issue still reproduces on the latest release before reporting. Older releases aren't patched; upgrade instead.

---

## Threat model

kcd assumes a typical home or office LAN where other hosts are **not**
trusted, a phone you deliberately paired, and a desktop session you control.

### Actors and what kcd intends to guarantee

| Actor | Can do by design | Must **not** be able to |
|---|---|---|
| **Any host on the LAN (unpaired)** | See kcd's discovery announcements (device name, type, ID); connect and send a pairing request, which you must accept | Use any plugin; read or write files; impersonate a paired device; exhaust memory, CPU or file descriptors; crash the daemon |
| **A paired device** | Everything its enabled plugins allow (table below) | Read files outside what kcd explicitly offers; run commands you didn't configure; write outside the download and cache directories; escape configured paths |
| **Local processes as your user** | Drive kcd fully through the IPC socket (`$XDG_RUNTIME_DIR/kcd/kcd.sock`, mode 0600) | n/a: same trust level as you |
| **A read-only IPC client** (only when `ipc.readonly_socket` is configured) | Query devices, status, battery, connectivity and MPRIS, and receive non-opt-in watch events | Send mutating commands, receive opt-in SMS or prompt events, or read credentials. The host operator is responsible for the socket's permissions and any sandbox mount |
| **Other local users** | Nothing | Reach the IPC socket or read keys and pairing state |

Reports that break a **"must not"** cell are in scope.

### What a paired device can do, per plugin

Pairing is a strong grant of trust. A paired device can do the following when
the plugin is enabled (all are enabled by default; see `[plugins]` in
`kcd.toml`):

| Plugin | Capability given to the paired device |
|---|---|
| `share` | Write files into your download directory; put text on your clipboard; open `http(s)` links in your browser (other URL schemes are refused). `share.auto_open` controls opening received files |
| `clipboard` | Read the clipboard you push, and set your clipboard |
| `runcommand` | Run **only the commands you listed** in `[commands]` / `[commands_per_device]`. The phone picks one by key; it can't supply arguments |
| `lockdevice` | Ask kcd to lock your session. Remote unlock is refused unless `[lockdevice] allow_remote_unlock = true` |
| `mousepad`, `presenter` | Move the pointer, click, and type into the focused window |
| `digitizer` | Create a virtual drawing tablet and inject pointer/stylus input through `/dev/uinput` |
| `mpris` | Control your media players; request album art for the playing track |
| `systemvolume` | Change your output volume and mute |
| `sftp` | Offer its storage for kcd to mount (kcd connects out to the phone) |
| `notification`, `sms`, `contacts`, `telephony`, `battery`, `connectivity` | Send data to you: notifications, messages, contacts, call state. These mostly expose *phone* data to *your* desktop |
| `findthisdevice`, `ping` | Play a sound and show a popup on your desktop |

### Security design

- **Encryption and identity (LAN):** every LAN connection uses TLS. Certificates are self-signed. At pairing, kcd pins the peer certificate's SHA-256 fingerprint, and later connections from that device must present the same certificate (trust on first use, like SSH). The certificate's CN must equal the device ID it claims.
- **Bluetooth transport:** the optional RFCOMM transport does **not** use TLS. BlueZ's `RequireAuthentication: true` requires an OS-level bond, and confidentiality depends on the Bluetooth BR/EDR link encryption. kcd still pins the peer certificate carried in the identity packet (SHA-256 plus CN) and rejects an unpaired device for anything except pairing. The identity packet contains only public metadata (device ID, name, type, capabilities and certificate); a simultaneous connect sends it while reading the peer's, so a bonded peer can see that metadata before application-level validation. SFTP is not offered over RFCOMM. The OS bond itself is managed by BlueZ or the desktop, outside kcd.
- **Pairing** needs explicit approval on both sides. `kcd pair` prints a verification code computed the same way as the official apps; compare it with the one on the phone.
- **Keys and state:** kcd creates `~/.config/kcd` as 0700 and writes `cert.pem` / `key.pem` as 0600. The generated `device_id` file sits beside them at 0600. Paired devices are in `~/.local/state/kcd/devices.json` (0600), and cached contacts under `~/.local/share/kcd/contacts/` are 0600 files in 0700 directories. SFTP mounts live under `$XDG_RUNTIME_DIR/kcd/mnt/` (or the state directory without a user session); they stay out of bulk-deletable user folders because `rm -rf` descends into a live mount. If you create `kcd.toml` yourself, keep it private too: it can contain commands that kcd will run.
- **IPC** is a Unix socket only you can open (0600). It's never exposed on the network. An optional `ipc.readonly_socket` provides inspection-only access for sandboxed or untrusted readers: `hello`, `devices`, `status`, `battery`, `connectivity`, `mpris.status`, and non-opt-in watch events. It refuses mutations, opt-in SMS/prompt events and credentials.
- **File transfers:** LAN transfers use a separate TLS connection that must present the paired device's pinned certificate. Bluetooth transfers use multiplexed channels inside the authenticated RFCOMM session, with the same size limit and an idle timeout.
- **Commands:** data from a peer is never passed to a shell. `runcommand` executes only command strings from your own config. `[hooks]` run user-configured argv arrays directly (never through a shell), receive the event JSON on stdin, and substitute `{payload.*}` per argument without shell interpretation.
- **SMS consent:** asking the phone for SMS makes it push every new message for the rest of the connection, so kcd only does so when a client explicitly subscribes to SMS events or you enable `sms.always_arm`.

### Out of scope

- Attacks that need your user account or root on the desktop, or physical access to an unlocked phone.
- Anything a paired device does with a capability listed in the table above, when you enabled that plugin. That's the trust pairing grants. (Exceeding that capability *is* in scope.)
- Weaknesses inherent to the KDE Connect protocol shared by all implementations (e.g. device names visible in discovery), unless kcd makes them worse.
- Denial of service that needs sustained flooding beyond what a single misbehaving LAN host can do, or that needs a paired device.
- Bugs in third-party tools kcd calls (`sshfs`, `notify-send`, `xdotool`…), unless kcd invokes them unsafely.
- Third-party clients and integrations listed in the README. Report those to their authors.

---

## Hardening your setup

kcd works out of the box with every plugin enabled. To reduce what a paired
device can do:

```toml
# ~/.config/kcd/kcd.toml
[plugins]
runcommand = false      # or keep it, and list only harmless commands in [commands]
lockdevice = false      # remote lock/unlock of your session
mousepad   = false      # remote keyboard and mouse
presenter  = false
digitizer  = false      # virtual drawing tablet via /dev/uinput
share      = true       # set false if you never receive files

[share]
auto_open = false       # don't open received files automatically
```

Then restart the daemon (`systemctl --user restart kcd`). A reload (`SIGHUP`) only reapplies `[commands]`, `[notifications]` filters and `log_level`. Also:

- **Pair only devices you own**, and check that the verification code matches on both screens.
- **Unpair devices you no longer use:** `kcd unpair <device-id>`. Review your pairings with `kcd devices`.
- **Firewall:** only open UDP 1716, TCP 1716 and TCP 1739–1764 on trusted networks (see the README's firewall section). On public Wi-Fi, stop kcd or block those ports.
- **Keep kcd updated.** Security fixes only go into the latest release.
- **If the phone is lost or reset:** unpair it in kcd. Its certificate stays trusted until you do.
