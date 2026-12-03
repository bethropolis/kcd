# kcd macOS: code review and bug hunt

For Codex: work top to bottom. One fix per commit, with a test where possible. Keep `CGO_ENABLED=0`, plugins never import plugins, `Handle()` returns immediately, config/IPC changes stay additive.

## Verdict

A solid port. Fix P0 and P1 before calling macOS "smooth".

**What was checked** (on Linux, from the code export):

- `go vet` clean for linux/amd64, darwin/arm64, darwin/amd64.
- Linux tests: 39 packages pass, 2 fail (see P0).
- Nothing was run on a real Mac. Mac behaviour below comes from reading the code.
- The scratch build used Go 1.24 with local copies of dependencies, not your Go 1.26 toolchain.

**What is done well:** AppleScript values are passed as argv (not spliced into script text), socket path length is checked, native input stays CGO-free through `purego`, SFTP only matches FUSE mounts, and the installer escapes XML and keeps user config.

## P0: fix first

| # | Problem | Where | Fix |
|---|---|---|---|
| 1 | `TestGoldenConfigs` fails (`legacy-user.toml`, `v1.22.toml`): new `"Presenter": {"Backend": "auto"}` is missing from golden JSON | `internal/config` | Update the golden files |
| 2 | `TestDarwinDesktopDependencies` fails: "got 5 dependency checks, want 6" | `internal/doctor` | Decide which list is right (code has osascript, pbcopy, pbpaste, afplay, sshfs) and align |
| 3 | Struct fields not `gofmt`-ed | `internal/plugins/presenter/presenter.go` | `gofmt -w` |

`docs/MACOS_TESTING.md` says everything passed. Both failing tests are OS-independent, so either the export differs from your tree or the report is stale. Run `go test ./...` and confirm.

## P1: real bugs

### 4. Scroll calls a variadic C function as a fixed one
`internal/macinput/input_darwin.go`, `scroll()`.

In [Apple's signature](https://developer.apple.com/tutorials/data/documentation/coregraphics/cgeventcreatescrollwheelevent.md), everything after `wheel1` is variadic. It is bound as a fixed five-argument function. On Apple Silicon, variadic arguments go on the stack, so horizontal scroll can receive garbage.

Fix: bind the non-variadic `CGEventCreateScrollWheelEvent2`:

```go
// source, units, wheelCount, wheel1, wheel2, wheel3
createScrollEvent func(uintptr, uint32, uint32, int32, int32, int32) uintptr
```

Also: `scrollStep` reduces every delta to -1, 0 or +1. Use pixel units (`units = 0`) and keep the magnitude, with a configurable multiplier and a remainder accumulator.

**Done when:** vertical scroll never moves sideways, and fast swipes scroll faster than slow ones.

### 5. Double click is two single clicks
`internal/plugins/mousepad/native.go`, `clickNative`.

Set `kCGMouseEventClickState` (field `1`) to `2` on the second down/up pair with `CGEventSetIntegerValueField`.

**Done when:** double-tap selects a word in TextEdit and opens a folder in Finder.

### 6. Drag can stay stuck
`internal/plugins/mousepad/mousepad.go`, `OnDisconnect` is empty. A held button is released only in `Close()`.

Fix: release on disconnect, and add an idle timeout (about 30 s) for a held button.

### 7. Clipboard watch dies on the first push error
`cmd/kcd/cli_clipboard.go`.

- `watchClipboardChanges` returns on any push error. Confirmed with a probe test: it exited after 2 reads on "phone offline".
- The device is resolved once at start, so it fails with zero or several devices.
- `pbpaste` runs without `LC_CTYPE=UTF-8`, which risks broken non-ASCII text.
- Nothing starts the watcher automatically.
- Password-manager items marked concealed are synced to the phone.

Fix: move the watcher into the daemon. Poll `NSPasteboard.changeCount` (via `purego/objc`), skip `org.nspasteboard.ConcealedType` and `TransientType`, push to every connected paired device that allows clipboard, log errors and continue. Respect `clipboard.send`. Guard against echoing text just received from the phone.

**Done when:** copy on Mac reaches the phone after a phone reconnect, with no terminal open.

### 8. "Find this Mac" is silent when muted
`internal/plugins/findthisdevice/findthisdevice.go`. The darwin branch returns before `unmuteAudio()`.

Fix: read mute and volume with `osascript`, unmute, raise volume, play, then restore both with `defer`.

### 9. Notifications lose information and stack up
`internal/plugins/notification/`.

- The app name is dropped, and the title can be empty. Use title = app name, subtitle = sender/title.
- `osascript` runs with `context.Background()` and no timeout.
- Android re-posts create repeated banners. Dedupe by notification ID plus content hash.
- Banners appear as Script Editor. The menu bar app fixes this (see the other file).
- `dbus` / `notify-send` backends fail silently on macOS, and `osascript` is accepted on Linux. Validate per OS and warn.
- Older issue: byte slicing (`text[:MaxBodyLength]`, `text[:512]` in `notification/handle.go`, `msgText[:120]` in `sms/handle.go`) can cut emoji in half. Truncate by runes.
- Older issue: ping, telephony, SMS and battery ignore the backend setting.

Still open from your testing: a WhatsApp notification produced no watch event. One thing to check: `SkipNonClearable` returns *before* the event is published. Log the packet at debug level to see which path it takes.

### 10. Presenter uses the wrong screen shape
`internal/plugins/presenter/presenter.go`.

Finder returns the union of all displays. Your `0,0,3390,1080` gives a ratio of about 3.1, so vertical movement is oversensitive and there are dead zones. Bounds are also read only once, and the call needs Automation permission.

Fix: use `CGDisplayBounds` of the display under the pointer (via `macinput`), refreshed at the start of each presenter session.

### 11. Slow reconnect after sleep or Wi-Fi change
`internal/discovery/network_other.go` does nothing on macOS, so broadcast backoff (up to 15 min) is never reset.

Fix: add `network_darwin.go` that reads an `AF_ROUTE` socket (pure Go), debounces about 2 s, and calls the reset callback. Change the other file's build tag to `!linux && !darwin`.

**Done when:** the phone reconnects within about 10 s of waking the Mac.

## P2: verify, then fix

| # | Risk | Detail |
|---|---|---|
| 12 | **Shortcuts may type the wrong key** (likely, verify first) | `typeText` always uses keycode 0 (the A key) plus a Unicode string and modifier flags, so Cmd+C may act as Cmd+A. When Ctrl/Cmd/Option is held, map ASCII to real ANSI keycodes. |
| 13 | No Accessibility check | macOS drops posted events silently. Add `AXIsProcessTrusted` to `kcd doctor` and log once. |
| 14 | Permission lost on rebuild | Ad-hoc signatures change per build. Sign with a stable identity (a self-signed certificate works for local use). |
| 15 | Received files | Blocklist in `share/sanitize.go` misses `.mpkg .scptd .mobileconfig .prefpane .saver .shortcut .jar .plugin .kext .qlgenerator .action .service .wflow`. Also set `com.apple.quarantine` on received files. |
| 16 | SFTP (never run live) | FUSE-T mounts show as NFS and are not matched. A mount-table error makes `mountExists` false, so unmount may report success. 5 s mount timeout may be short. Default mount folder is hidden; add `volname` and a visible location. |
| 17 | Lock | `pmset displaysleepnow` only locks if a password is required immediately. State is always false. Say so in `kcd doctor`. |

## Docs and build

- README contradicts itself: the table lists Lock, the macOS paragraph says locking is unsupported.
- The report says no new Go dependencies, but `go.mod` adds `purego`.
- The report contains "sshfs and sshfs".
- `flake.nix`: `vendorHash` probably needs updating after adding `purego` (not verified).
- `CLIENT_GUIDE.md` / `IPC_PROTOCOL.md` show only the Linux socket path. Add `~/Library/Caches/kcd-run/kcd/kcd.sock`.
- If `XDG_RUNTIME_DIR` is set in your shell but not in launchd, CLI and daemon use different sockets.
- `kcd doctor` shows optional items in red. Use a warning level.
- The install script sets up no log rotation.
- `config_set` writes a file but IPC `reload` applies nothing. Say clearly that a restart is needed.

## Suggested features, by value

1. Menu bar app (see `MACOS_MENUBAR_PLAN.md`)
2. Native notifications with reply and actions
3. Automatic clipboard sync (fix 7)
4. Sleep/wake reconnect (fix 11)
5. `kcd setup`: guided permissions, service install, pairing
6. Signed and notarized app, plus a Homebrew tap
7. Finder Quick Action "Send to phone"
8. `kcd command-add` (already in your TODO)
9. Mac media control and pause-on-call (Music, Spotify)

## Roadmap

1. **Green build:** 1–3
2. **Input:** 4, 5, 6, 12, 13
3. **Daily use:** 7, 8, 9, 11
4. **Polish:** 10, 14–17, docs
5. **Menu bar app**

## Still to test on your Mac

Scroll, keyboard and shortcuts, drag, Retina and multi-display, SFTP, lock, find-this-Mac while muted, reconnect after sleep, clean install and uninstall.
