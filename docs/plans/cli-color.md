# CLI color: subtle, opt-out-safe

Date: 2026-12-12. Author: Claude. Executor: OpenCode. Branch base: `bluetooth/macos-on-dev-next`.

## Findings (verified)

- No color dependency in `go.mod` (deps: toml, uinput, purego, dbus, zeroconf, sftp, urfave/cli, zap, x/*). **Do not add one** (AGENTS: ask before new deps; stdlib is enough, ~50 lines).
- Only color today: inline ANSI in `cmd/kcd/cli_doctor.go` (`useColor := TERM != "" && NO_COLOR == ""`). It never checks that stdout is a terminal, so `kcd doctor | cat` leaks escapes.
- Plain output surfaces: `cmd/kcd/cli_devices.go` (`printDeviceTable`), `cli_status.go`, `cli_battery.go`, `cli_pair.go`, `cli_watch.go` + `format_event.go`, `cli_device.go` (`printJSON`), `cli_bluetooth.go` (`renderBluetoothList`), errors/warnings on stderr in `main.go`.
- `fmt` width verbs (`%-10s`) count escape bytes, so colored cells misalign tables unless padded before coloring.

## Design

New package `internal/termcolor` (stdlib only; may import nothing from kcd).

```go
type Style int // Dim, Red, Green, Yellow, Cyan (+ Bold only if needed)
type Palette struct{ enabled bool }
func For(w *os.File) Palette                // detect for one stream (stdout or stderr)
func Detect(env func(string) string, isTTY bool, mode Mode) bool   // pure, testable
func (p Palette) Enabled() bool
func (p Palette) Paint(s Style, text string) string // returns text unchanged when disabled
func Pad(text string, width int) string             // pads by visible rune width, ignores ANSI
```

Detection order (first match wins), evaluated **per stream**:
1. `--color=never` (global flag) -> off; `--color=always` -> on.
2. `NO_COLOR` set to any non-empty value -> off (no-color.org). Wins over everything except `--color=always`.
3. `CLICOLOR_FORCE` non-empty and != "0" -> on.
4. `CLICOLOR=0` -> off. `TERM=dumb` or empty -> off.
5. Stream is not a terminal (`fi.Mode()&os.ModeCharDevice == 0`) -> off.
6. Otherwise on.

Global flag: `--color auto|always|never` (default `auto`) on the root command in `cmd/kcd/main.go`; resolved once into a package-level `termcolor.SetMode`. Wire end to end (rule 17): flag -> mode -> `Detect` -> every printer; document in `docs/CLI.md`, completions in `packaging/`, README Configuration/Output note. No config-file key (CLI-only; avoids daemon/config churn).

Palette (subtle, 16-color ANSI only, no 256/truecolor, no bold except headings if needed):

| Use | Style |
|---|---|
| table headers, separators, labels, "optional" | Dim |
| success, `PAIRED`, connected true, `✓` | Green |
| failure, errors (`error:` prefix on stderr), `✗` | Red |
| warnings (`warning:` prefix), pending pair states, `•` optional | Yellow |
| device IDs / addresses | none (keep copy-paste clean) |

Rules: never color `--json` output; never color anything piped; never color the verification code or any value the user copies; color only a token (state word, prefix, glyph), not whole lines; unchanged text content (tests that compare strings must pass with color disabled).

## Tasks (exact files)

1. **`internal/termcolor/termcolor.go`, `termcolor_test.go`** (new): `Style`, `Mode` (`Auto|Always|Never`), `SetMode`, `Detect`, `For`, `Paint`, `Pad`. Table tests for every row of the detection order using injected env + isTTY; `Pad` with and without ANSI and with multibyte (`✓`, `—`).
2. **`cmd/kcd/main.go`**: add root `--color` flag (values validated, error text names allowed values); set mode before commands run (`Before` hook). Route the existing `warning:`/error writes through `Palette` for `os.Stderr`.
3. **`cmd/kcd/cli_doctor.go`**: delete the inline ANSI; use `For(os.Stdout)`. Behaviour with color off must be byte-identical to today.
4. **`cmd/kcd/cli_devices.go`**: color STATE (`PAIRED` green, `UNPAIRED` dim, pending yellow), CONNECTED (`true` green, `false` dim), header and rule dim. Use `Pad` so columns align. Same for `renderBluetoothList` in `cli_bluetooth.go` (`yes` green / `no` dim; "Last dial error" yellow).
5. **`cmd/kcd/cli_pair.go`, `cli_status.go`, `cli_battery.go`**: color result lines minimally (`Paired with ...` green token, `Rejected`/`Refusing` red token, battery low yellow). Leave verification codes uncolored.
6. **`cmd/kcd/cli_watch.go`, `format_event.go`**: dim the timestamp/event-type column only; keep the clear-screen sequence (`\033[2J`) gated on color/TTY too (it already leaks into pipes - make it conditional on stdout being a terminal, and keep behaviour when it is).
7. **Docs**: `docs/CLI.md` (global flag, env vars, palette), `README.md` (one short "Colors" paragraph: `NO_COLOR`, `--color`), `packaging/kcd.{bash,zsh,fish}-completion` (`--color` values).
8. **Tests** in `cmd/kcd`: golden-style string tests that run each printer with color off (exact old output) and on (contains expected escapes, and `ansiStrip(on) == off`). `kcd doctor | cat` equivalent: assert no escape when stdout is a pipe.

## Constraints / edge cases

- No new dependency; no `golang.org/x/term` (x/sys is present but stdlib `ModeCharDevice` is enough and works with `CGO_ENABLED=0`).
- Output to a pipe/file/CI never contains escapes unless `--color=always` or `CLICOLOR_FORCE`.
- stderr and stdout detected independently (`kcd x 2>err.txt` keeps stdout colored).
- Do not touch daemon logs (zap), IPC JSON, event JSON, or `printJSON`.
- Windows is not a CI target; keep code portable (no unix-only syscalls) anyway.
- Comment policy: explain why only; godot-terminated comments.

## Verification

```bash
gofmt -l .
go vet ./...
golangci-lint run
CGO_ENABLED=1 go test -p 1 -race -count=1 ./cmd/... ./internal/termcolor/...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/kcd ./cmd/kcd
NO_COLOR=1 ./bin/kcd doctor | cat -v         # no ^[ sequences
./bin/kcd doctor | cat -v                     # piped: no ^[ sequences
CLICOLOR_FORCE=1 ./bin/kcd doctor | cat -v    # escapes present
./bin/kcd --color=never doctor | cat -v      # none
```
Known pre-existing failures on macOS (not yours): digitizer protocol-matrix test, `internal/device` logger race, clipboard socket-path tests.

---

## Addendum: appealing `--help` output (2026-12-13)

### Current state (verified on the built binary with `CLICOLOR_FORCE=1`)
`installColorHelp`/`colorizeHelp` in `cmd/kcd/main.go` wraps `cli.HelpPrinter` and only **dims** section headers and the flag token. Dim is nearly invisible on many themes, command names (the part users scan for) stay plain, and the palette is chosen from `os.Stdout` even when urfave writes help to stderr (usage errors).

### Goal
`kcd --help`, `kcd <cmd> --help`, `kcd help` read at a glance: clear hierarchy, still subtle (16-color ANSI, no backgrounds, no 256/truecolor), identical text when color is off.

### Style map (add `StyleBold` and `StyleBoldCyan` or compose `Bold`+`Cyan` in `termcolor`)

| Element | Style |
|---|---|
| Section headers (`NAME:`, `USAGE:`, `COMMANDS:`, `OPTIONS:`, `GLOBAL OPTIONS:`, category titles) | Bold |
| `kcd` program name in the NAME and USAGE lines | Bold |
| Command and subcommand names in the COMMANDS lists (and aliases) | Cyan |
| Flag tokens (`--json`, `-w`, `--config string`) | Cyan (value-type word like `string` stays plain) |
| `[$ENV_VAR]`, `(default: ...)`, `(required)` annotations | Dim |
| Descriptions, VERSION value, usage placeholders (`[options]`) | plain |
| Copyable values (paths in defaults, env names) | never bold/underlined; Dim only for the annotation wrapper |

### Implementation notes (OpenCode, exact files)
1. **`internal/termcolor/termcolor.go`**: add `StyleBold` (SGR 1); allow composing (`Paint(StyleBold|StyleCyan, ...)` via a small `Styles ...Style` variadic or a `Combine` helper). Remove unused `StyleCyan` doubt: it is now used. Tests for the new codes and `Pad` still ignoring them.
2. **`cmd/kcd/main.go` -> move help code to new `cmd/kcd/help_color.go`** (keep `main.go` small): replace the line-by-line heuristic with a section-aware pass. State machine over lines: header line (`^[A-Z][A-Z \-/&]*:$`) switches section; in command-list sections color the first token (and `, alias`) of each indented line; in option sections color the leading `-`-token(s) up to the first double space, then dim a trailing `[$VAR]` and `(default: ...)`. Everything else untouched. Work on rendered text only, never on templates (do not fork urfave's templates).
3. **Palette source**: derive from the writer passed to the printer: `*os.File` -> `termcolor.For(f)`; any other writer -> plain. Never `os.Stdout` unconditionally (help for a usage error goes to stderr).
4. **Categories (needs user OK, low risk)**: group `COMMANDS` with urfave `Category` so the long flat list becomes scannable: *Daemon* (daemon, status, doctor, config, version, dbus), *Devices* (devices, connect, pair, unpair), *Actions* (ping, battery, connectivity, findmyphone, lock, unlock, share, clipboard, run, notify, reply, dismiss, call, sms, contacts), *Media & system* (mpris, volume, sftp, watch). Pure grouping, no behavior change; keep alphabetical inside groups. If the user declines, skip this task.
5. **Tests** (`cmd/kcd/help_color_test.go`): render `kcd --help`, `kcd devices --help`, `kcd sftp --help` into a buffer through the printer with color on and off: (a) off == current plain output byte for byte (store as golden), (b) `ansiStrip(on) == off`, (c) every command name in the COMMANDS block is wrapped, (d) `[$VAR]` and `(default: ...)` are dim, (e) a non-file writer and a pipe stay plain, (f) `NO_COLOR=1` stays plain, `--color=always` overrides.
6. **Docs**: one screenshot-free example block in `docs/CLI.md` (Colors section) listing the style map; README "Colors" note unchanged except mention that help is colored.

### Constraints
- Same detection rules as the rest of the CLI (no escapes in pipes/`NO_COLOR`).
- Do not change help text content, ordering within sections, or flag definitions (besides adding `Category` if approved).
- No new dependency; no template forking.

### Verification
```bash
gofmt -l . && go vet ./... && golangci-lint run ./cmd/... ./internal/termcolor/...
CGO_ENABLED=1 go test -race -count=1 ./cmd/... ./internal/termcolor/...
CGO_ENABLED=0 go build -o bin/kcd ./cmd/kcd
./bin/kcd --help | cat -v | grep -c $'\\^\\['          # 0 when piped
NO_COLOR=1 CLICOLOR_FORCE=1 ./bin/kcd --help | cat -v | grep -c '\^\['   # 0
CLICOLOR_FORCE=1 ./bin/kcd --help | cat -v | head -30   # headers bold, names cyan
```

---

## Addendum 2: distinct header color + EXAMPLES in every `--help` (2026-12-13)

Requests: (1) section headers (`NAME:`, `USAGE:`, `COMMANDS:`, `OPTIONS:`...) should have their own color, not just bold; (2) every command's help (`kcd config --help`, `kcd ping --help`, ...) should show a good usage example.

### Findings (built binary, 2026-12-13)
- Help colorization exists in `cmd/kcd/help_color.go` (bold headers, cyan names/flags, dim annotations). Bold alone reads as "no color" on many themes.
- Only `kcd pair` and `kcd connect` have a `Description`; no command has examples. Leaf commands such as `kcd ping` show just `USAGE: kcd ping [options] [device-id]`.
- Nested help (`kcd sms send --help`, `kcd config show --help`) wrote to **stderr** in the check (empty stdout). Verify; if confirmed, help requested with `--help` must go to stdout so `kcd sms send --help | less` works. Only usage *errors* belong on stderr.

### 1. Header color
New style map (replaces the header row of Addendum 1):

| Element | Style |
|---|---|
| Section headers (`NAME:` `USAGE:` `DESCRIPTION:` `COMMANDS:` `OPTIONS:` `GLOBAL OPTIONS:` `EXAMPLES:` and category titles) | Bold + Yellow |
| Command path in the NAME line (`kcd sms send`) | Bold |
| Command / flag names | Cyan (unchanged) |
| Example comment lines (`# ...`) | Dim |
| `<placeholder>` / `[optional]` tokens inside examples and USAGE | Yellow (non-bold) |

Add `termcolor` composition (`Paint(StyleBold|StyleYellow)` or variadic styles) and `StyleYellow` use for headers; keep 16-color only. No other change to detection rules.

### 2. EXAMPLES section
Mechanism (no template forking): a registry `cmd/kcd/help_examples.go`:

```go
type example struct{ Cmd, Note string }           // Cmd without "$ ", Note optional
var helpExamples = map[string][]example{ "kcd ping": {...}, ... } // key = full command path
```

The help printer (same hook as `installColorHelp`) appends an `EXAMPLES:` block after the rendered help when `data` is a `*cli.Command` whose full path is in the registry. Layout:

```
EXAMPLES:
   # Send a test notification to your phone
   kcd ping 2b865acec16640edbb0550885e184f62

   # Watch battery events as they arrive
   kcd watch --events battery.update
```

Rules: no `$ ` prompt (copy-paste friendly); IDs/addresses are obvious placeholders (`<device-id>`, `AA:BB:CC:DD:EE:FF`), never real values; 1-3 examples per leaf, parents show 2-3 of their most useful subcommands; plain when color is off (same text, minus escapes); the section is added with color on or off (it is content, not decoration).

Draft content (OpenCode: verify every flag against the command definition, adjust wording):

| Path | Examples |
|---|---|
| `kcd` | `kcd daemon` (start the daemon); `kcd pair` (listen for pair requests); `kcd devices`; `kcd ping <device-id>` |
| `kcd daemon` | `kcd daemon --log-level debug` |
| `kcd devices` | `kcd devices`; `kcd devices --connected --json`; `kcd devices --os-bonds` |
| `kcd connect` | `kcd connect 192.168.1.50`; `kcd connect AA:BB:CC:DD:EE:FF` (Bluetooth) |
| `kcd pair` | `kcd pair` (listen); `kcd pair <device-id>`; `kcd pair --bluetooth AA:BB:CC:DD:EE:FF` |
| `kcd unpair` | `kcd unpair <device-id>` |
| `kcd ping` | `kcd ping`; `kcd ping <device-id>` |
| `kcd battery` | `kcd battery`; `kcd battery --json <device-id>` (only if `--json` exists) |
| `kcd share` | `kcd share <device-id> ~/Pictures/photo.jpg` |
| `kcd clipboard` | `kcd clipboard`; `kcd clipboard --watch` |
| `kcd sms send` | `kcd sms send <device-id> +15551234567 "On my way"` |
| `kcd sftp mount` | `kcd sftp mount <device-id>` |
| `kcd mpris` | `kcd mpris status`; `kcd mpris toggle`; `kcd mpris seek +30s` |
| `kcd volume` | `kcd volume list <device-id>`; `kcd volume set <device-id> ...` |
| `kcd run` | `kcd run list <device-id>`; `kcd run exec <device-id> <key>` |
| `kcd watch` | `kcd watch`; `kcd watch --events battery.update,device.connected --json` |
| `kcd config` | `kcd config check`; `kcd config show`; `kcd config path` |
| `kcd doctor` | `kcd doctor`; `kcd --config ~/.config/kcd/kcd.toml doctor` |
| `kcd status` | `kcd status` |
| remaining commands (lock, unlock, findmyphone, reply, dismiss, notify, call, contacts, connectivity, version, dbus) | one realistic example each |

### Tasks (exact files)
1. `internal/termcolor`: style composition + tests (bold+yellow, dim, nested reset behavior).
2. `cmd/kcd/help_color.go`: header style change; yellow `<...>`/`[...]` tokens in USAGE and examples; keep `ansiStrip(on) == off` for the colored part.
3. `cmd/kcd/help_examples.go` (new): registry + `renderExamples(path)`; hook into the printer in `help_color.go`.
4. Fill the registry for **every** command/subcommand (use `app.Commands` walk to find them).
5. `cmd/kcd/help_examples_test.go`: (a) every non-hidden leaf command has >=1 example; every parent has >=1; (b) each example's `kcd ...` tokens resolve to a real command path and every `--flag` used exists on that command (parse the example with the real command tree, do not execute); (c) no example contains a real device ID, token, or `$ ` prefix; (d) printer output on a pipe still contains the EXAMPLES block (plain) and zero escapes; (e) on-stripped == off for several commands.
6. Stdout/stderr: if nested `--help` goes to stderr, fix it (set the right writer for help vs error) with a test that `kcd sms send --help` writes to stdout and a usage error still writes to stderr.
7. Docs: `docs/CLI.md` (note that every command's help ends with examples; keep the style table); README unchanged.

### Constraints
- Do not change command behavior, flags, or existing help text.
- Examples are documentation only: never executed, never include secrets, IDs, or real addresses.
- Same detection rules (NO_COLOR, `--color`, pipes).

### Verification
```bash
gofmt -l . && go vet ./... && golangci-lint run ./cmd/... ./internal/termcolor/...
CGO_ENABLED=1 go test -race -count=1 ./cmd/... ./internal/termcolor/...
CGO_ENABLED=0 go build -o bin/kcd ./cmd/kcd
./bin/kcd config --help | tail -12                 # EXAMPLES present, plain when piped
./bin/kcd sms send --help 2>/dev/null | head -3    # stdout, not stderr
CLICOLOR_FORCE=1 ./bin/kcd ping --help | cat -v    # headers bold yellow, examples dim/cyan
NO_COLOR=1 CLICOLOR_FORCE=1 ./bin/kcd ping --help | grep -c $'\x1b'   # 0
```
