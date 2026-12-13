# Clipboard image → temp file → share → delete

Goal: `kcd clipboard [device-id]` (and `--watch`) with an **image** on the clipboard sends it as a file instead of failing or silently doing nothing, then removes the temp file.

## Findings (code, 2026-12-13)
- `internal/plugins/clipboard/push.go` `Push` reads text only (`wl-paste -n`, `xclip -o`, `pbpaste`). Image on clipboard: macOS `pbpaste` returns empty → silent `nil`; Wayland/X11 error out (`No suitable type`/target errors), not matched by `isNoSelection`, so the backend gets invalidated and the CLI reports a failure.
- The CLI only calls IPC `clipboard_push` (`internal/daemon/ipc_routes_clipboard.go`), so the **daemon** (which owns clipboard access) must do the image work.
- `share.SendFile` (`internal/plugins/share/send.go`) is **asynchronous**: it returns after queuing the invitation; a goroutine opens the file only when the phone connects (`AcceptAndSend` / `sender.Send`). Deleting the temp file when `SendFile` returns would break the transfer. Cleanup must hook the end of that goroutine.
- Invariant: a plugin never imports another plugin. Clipboard cannot call share; the daemon route composes them.

## Design
1. **Clipboard plugin**: new `ReadImage(ctx) (data-written-path string, cleanup func(), mime string, err error)` (exact shape below) that detects an image and writes it to a temp file. Returns `ErrNoImage` (typed, `errors.Is`) when the clipboard holds no image. Push keeps its text behavior.
2. **Share plugin**: new `SendFileThenRemove(ctx, dev, path)` (or `SendFile` with a variadic `WithOnDone(func())` option, preferred: no signature break) invoking `onDone` exactly once after the transfer goroutine ends (success, failure, or timeout) **and** on every early-return error path in `SendFile` (stat failure, `PreparePayloadSend`, packet build, `dev.Send` failure). Never leaks the file.
3. **Daemon route** (`ipc_routes_clipboard.go`): `clipboard_push` order: try text push; if clipboard text is empty/absent, try `ReadImage`; on image → `shareSendWithCleanup`. Needs both plugins (`Clipboard`, `Share`): resolve via the plugin registry (see `deviceRoute`/`pluginRoute` helpers). If the Share plugin is disabled, return a typed error (`ipc.Err(..., "share plugin disabled")`), file removed.
4. **IPC (additive)**: keep `clipboard_push` request unchanged; response `data` gains optional `{"kind":"text"|"image","file":"clipboard-20261213-153045.png"}` (omit for text to stay byte-compatible). Update `docs/IPC_PROTOCOL.md`, `docs/schema/ipc.schema.json`, `pkg/client` (`ClipboardPush` keeps its signature; add `ClipboardPushResult` or return result via a new method). CLI prints `Clipboard image sent to <id> (clipboard-….png)` vs the existing text line.
5. **Watch mode**: `--watch` darwin polls `pbpaste` text only. Image copies are not detected by text compare. Phase 2 (separate step, same plan): compare a cheap fingerprint of the image (macOS `NSPasteboard changeCount` is not reachable without cgo/osascript, so poll `osascript` only when `pbpaste` is empty? **decision for the user**: leave watch text-only in v1 and document it). Do not add an idle timer beyond the existing 1 s watch ticker.

### Reading the image per backend (no new Go dependency, external tools only; log + clear error if missing)
| Backend | Detect | Read |
|---|---|---|
| Wayland | `wl-paste --list-types` contains `image/png` (else `image/jpeg`, `image/bmp`...) | `wl-paste --type image/png` → temp file (stream to file, never into memory) |
| X11 | `xclip -selection clipboard -t TARGETS -o` contains `image/png` | `xclip -selection clipboard -t image/png -o` |
| macOS | `osascript -e 'clipboard info'` contains `«class PNGf»` (or `TIFF`) | `osascript` writing `the clipboard as «class PNGf»` to the temp path via `open for access` (no `pngpaste`; ask the user before requiring it) |
Non-PNG types: write with the matching extension (`.jpg`, `.bmp`); macOS TIFF-only clipboards request PNGf, which the system converts.

### Temp file rules
- Directory: `os.MkdirTemp` under `$XDG_CACHE_HOME/kcd/clipboard/` (macOS: user cache dir), mode 0700, created with `O_EXCL` file mode 0600; not world-readable and not the default shared `/tmp`.
- Name: `clipboard-YYYYMMDD-HHMMSS.<ext>` (this is what the phone shows).
- **Size cap**: hard max (e.g. 64 MiB, constant with the reason) enforced while streaming via `io.LimitReader`; over the cap → delete, error "clipboard image too large".
- Cleanup: removed by `onDone`; on daemon start remove stale `clipboard/` leftovers older than 1 h (crash safety, one-shot, no timers). Shutdown: remove the in-flight files via the plugin's `io.Closer`.
- No clipboard content in logs; log only sizes and file base names.

## Tasks (exact files)
1. `internal/plugins/clipboard/image.go` (new): `ReadImage`, per-backend detect/read via the existing injectable runner (`internal/sysexec`), `ErrNoImage`, size cap, temp dir helper. `image_test.go` with fake runner: each backend, no-image, oversize, tool missing, file mode 0600/dir 0700.
2. `internal/plugins/share/send.go`: `WithOnDone` option (or `SendFileThenRemove`); call it in all exit paths. Tests: success, transfer error, `dev.Send` error, stat error all invoke it once; file gone afterward.
3. `internal/daemon/ipc_routes_clipboard.go`: compose; tests with `testutil` mock peer: text present → text path unchanged; empty text + image → share packet `kdeconnect.share.request` with `clipboard-*.png` then file removed after completion event; share disabled → typed error and file removed.
4. `internal/ipc/proto.go` + docs/schema + `pkg/client/client_clipboard*.go` (additive) + `cmd/kcd/cli_clipboard.go` output line; completions only if flags added (none planned).
5. `docs/CLI.md`, `docs/IPC_PROTOCOL.md`, `packaging/kcd.example.toml` (nothing unless a size-cap key is wanted: **decision**: constant, not config, per AGENTS rule 17).
6. Stale-file sweep at daemon start (`internal/daemon`), with test.

## Constraints
- CGO_ENABLED=0; no new Go dependency; stream, never buffer the image; 4 KiB mux/credit rules untouched; plugin-never-imports-plugin; `Handle`-style goroutines must not use the dispatcher ctx; IPC additive only; no secrets/content in the event bus (the `share.complete` event already carries only file name + success).
- Text behavior and existing tests must not change.
- Timeouts: reuse `clipboardTimeout`; image read gets its own bounded timeout (explain in a comment).

## Verification
```bash
gofmt -l . && go vet ./... && golangci-lint run
CGO_ENABLED=1 go test -p 1 -race -count=1 ./internal/plugins/clipboard/... ./internal/plugins/share/... ./internal/daemon/... ./internal/ipc/... ./pkg/client/... ./cmd/...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/kcd ./cmd/kcd
# manual (macOS): copy a screenshot to clipboard (Cmd+Ctrl+Shift+4), then
./bin/kcd clipboard <device-id>   # phone receives clipboard-*.png; ls $(dirname cache)/kcd/clipboard is empty afterwards
```

## Open decisions for the user
1. `--watch` stays text-only in v1? (recommended yes)
2. Require `pngpaste` on macOS, or use the `osascript` path (recommended: osascript, no install)?
3. Size cap 64 MiB acceptable?

---

## Advisor corrections (Opus, 2026-12-13) — these supersede conflicting text above

1. **Detect by clipboard types first, not "text then fall back".** On an image-only clipboard `wl-paste -n` / `xclip -o` exit non-zero ("no suitable type" / "target STRING not available"); `isNoSelection` does not match, so `runClipboard` invalidates the backend and `Push` errors before any fallback runs. New order in the daemon route / plugin:
   - Wayland: `wl-paste --list-types`; X11: `xclip -selection clipboard -t TARGETS -o`; macOS: run `osascript -e 'clipboard info'` only when `pbpaste` is empty.
   - A text type present → existing text path, unchanged. No text type but an image type → image path. Neither → existing no-selection behavior.
   - Test: image-only clipboard causes **no backend invalidation and no error**.
2. **No `sysexec` buffering for images.** `sysexec.Output/Run` return `[]byte` (buffers the image) and the clipboard plugin does not use `sysexec` anyway (raw `exec.CommandContext` + injectable `probe`). Specify instead:
   - Linux: `exec.Cmd` with `Stdout` = the 0600 temp file wrapped in a capped writer that errors past 64 MiB; on error kill the process and delete the file. (`io.LimitReader` does not apply to subprocess stdout.)
   - macOS: `osascript` writes the file itself; enforce the cap by `stat` after writing, delete if over.
   - Pass the temp path as **argv** (`osascript -e 'on run argv …' -- <path>`), never interpolated into script text (AGENTS.md argv rule).
   - Make the image reader injectable like `probe` for tests.
3. **`onDone` exactly once via `sync.Once`.** In `SendFile` the transfer goroutine starts before `NewPacket`/`dev.Send`; if `dev.Send` fails the error path closes the sender and the goroutine also exits, so a naive hook fires twice. Call `onDone` on the **pre-goroutine** error paths only (open, stat, dir, `PreparePayloadSend`, `ListenSidechannel`) and at the end of the goroutine; do **not** call it separately on post-spawn error paths. Test the `dev.Send`-failure case asserts exactly one call.

Smaller additions:
- Image path honors the clipboard **send toggle** (`p.send == false` → no image send either).
- `deviceRoute` resolves one plugin name: inside the Clipboard route callback, look up the Share plugin separately via the plugin registry; do not change the helper's signature.
- Manual macOS check must use the **real daemon** (not only the CLI): `osascript` clipboard access from a launchd/daemon context is unverified. Screenshot to clipboard → `kcd clipboard <id>` → phone receives file → cache dir empty.
- Known limitation (document, not a bug): a file copied in Finder/a file manager puts its name on the clipboard as text; the text path sends the name, not the file.
- Open decisions stay as recommended (watch text-only, `osascript`, 64 MiB constant).
