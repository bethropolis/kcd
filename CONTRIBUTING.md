# Contributing to kcd

Thanks for helping make kcd better. This guide covers how to get a working
setup, what we expect from a change, and how to get it merged.

- **Found a security issue?** Don't open a public issue. See [SECURITY.md](SECURITY.md).
- **Using an AI coding agent?** It should read [AGENTS.md](AGENTS.md). Humans will find it a useful map of the codebase too.

---

## Ways to contribute

| You want to… | Start here |
|---|---|
| Report a bug | Open an issue with your kcd version (`kcd --version`), distro, phone and KDE Connect app version, and the output of `kcd doctor`. Add logs from `kcd --log-level debug daemon` if you can (scrub device IDs and IPs if you want) |
| Suggest a feature | Open an issue describing the use case before writing code, especially for new config keys, IPC commands or plugins |
| Fix a bug or add a feature | Read this guide, then open a PR |
| Improve docs | PRs welcome. `docs/` and `packaging/kcd.example.toml` must describe the code as it is today |
| Build a client, widget or integration | Use the IPC socket: [docs/CLIENT_GUIDE.md](docs/CLIENT_GUIDE.md) and [docs/IPC_PROTOCOL.md](docs/IPC_PROTOCOL.md). Then add your project to the Community table in the README |

---

## Development setup

### Toolchain

The versions are pinned in [`mise.toml`](mise.toml): Go 1.26.10, golangci-lint
2.11, hk 2.4.0. With [mise](https://mise.jdx.dev):

```bash
mise install          # installs the pinned toolchain
hk install            # git pre-commit hook: gofmt, vet, golangci-lint, go mod tidy
```

Without mise, install the same versions by hand. A newer local golangci-lint
than CI's means local checks can pass while CI fails.

Optional: [`just`](https://just.systems) for the shortcuts below, and the
runtime tools some plugins call (`sshfs`, `notify-send`, `wl-clipboard` or
`xclip`, `pactl` or `wpctl`, `xdotool` / `ydotool` / `wtype`). `kcd doctor`
tells you which ones are missing.

### Build and run

```bash
just build                               # CGO_ENABLED=0 static build → bin/kcd
systemctl --user stop kcd.socket kcd.service   # stop both: the socket would respawn the installed daemon
./bin/kcd --log-level debug daemon       # run in the foreground
./bin/kcd devices                        # in another terminal; talks to the same socket
```

To keep your real config, pairings and socket separate while developing, use a
named instance. `KCD_INSTANCE` isolates the config, state, cache and runtime
socket automatically:

```bash
export KCD_INSTANCE=dev
./bin/kcd --log-level debug daemon
./bin/kcd devices
```

A fresh instance means a fresh device ID and certificate, so you'll pair the
phone with the dev instance separately.

### Testing against a phone

Install KDE Connect on Android (F-Droid or Play Store), join the same network,
open the firewall (UDP 1716, TCP 1716 and 1739–1764; see the README), then
`./bin/kcd pair`. For protocol or interop changes, test on a real phone and
say in the PR which app version you used.

For Bluetooth changes, also record the BlueZ version, adapter chipset, kernel,
and whether LAN was enabled or disabled during the test.

### Reference repositories

For protocol and interoperability work, keep local clones of the upstream KDE Connect repositories in `reference/`:

```bash
git clone https://invent.kde.org/network/kdeconnect-meta.git reference/kdeconnect-meta
git clone https://invent.kde.org/network/kdeconnect-android.git reference/kdeconnect-android
```

The `reference/` directory is ignored by git and used for inspecting wire schemas and Android implementation details.

---

## Making a change

### Before you start

- For anything larger than a small fix, open or comment on an issue first, so nobody duplicates work and the design is agreed.
- Read the relevant part of [AGENTS.md](AGENTS.md): the absolute rules (static binary, streaming, non-blocking `Handle`, compatibility), architecture invariants, and comment policy apply to everyone.
- For protocol work, check the official spec at <https://invent.kde.org/network/kdeconnect-meta> and the Android app's behaviour at <https://invent.kde.org/network/kdeconnect-android>. Where they disagree, interoperating with Android wins: accept what Android sends, and send what the spec says.

### Code standards (short version)

- **Static binary:** `CGO_ENABLED=0`. New dependencies must build without cgo, and need a reason.
- **Never block `Handle()`.** Do I/O in a goroutine with its own context, never the one passed to `Handle`.
- **Peer input is untrusted.** Validate fields, cap sizes, and never turn peer strings into paths or commands without sanitising.
- **Stay compatible.** Existing configs, `devices.json`, IPC clients and CLI flags keep working. New config keys default to current behaviour; IPC changes are additive.
- **Zero idle cost.** No timers or polling when nothing is happening.
- **Logging** through `internal/log`, with no secrets or message content in logs.
- **Comments explain *why*.** No change narration, no `TODO`s (the linter rejects them), and every comment ends with a period.

The full list, with the reasoning, is in [AGENTS.md](AGENTS.md).

### Tests

- Bug fixes include a test that fails without the fix.
- New behaviour includes unit tests next to the code, plus an integration test in `internal/integration` (build tag `integration`) when it crosses the daemon/IPC/peer boundary.
- Helpers already exist: `testutil.NewMockPeer` (a fake KDE Connect peer), `testutil.StartTestDaemon` (daemon plus IPC client), `log.NewTest` / `log.Observe`.
- No `time.Sleep` to wait for goroutines. Use channels and bounded waits.

### Run the checks CI runs

```bash
gofmt -l .                                              # must print nothing
go vet ./...
golangci-lint run
CGO_ENABLED=1 go test -p 1 -race -count=1 ./...         # the race detector needs cgo; tests only
CGO_ENABLED=1 go test -tags integration -race -count=1 ./internal/integration/...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/kcd ./cmd/kcd && file bin/kcd   # "statically linked"
go mod tidy && git diff --exit-code go.mod go.sum
go mod verify
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags="-s -w" -o /dev/null ./cmd/kcd
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o /dev/null ./cmd/kcd
```

CI runs the same suite across `linux/{amd64,arm64,arm(v7)}` and
`darwin/{amd64,arm64}`, and validates `.goreleaser.yaml`. For hot-path changes
(`internal/protocol`, `internal/bluetooth`), run `scripts/bench-check.sh` and
compare before/after on the same host.

`just test` and `just integration` are shortcuts. `hk check` runs the pre-commit set.

### Docs that change with the code

| You changed… | Update |
|---|---|
| An IPC command or payload | `docs/IPC_PROTOCOL.md`, `docs/schema/ipc.schema.json`, `docs/CLIENT_GUIDE.md`, `pkg/client` |
| An event type or payload | `docs/IPC_PROTOCOL.md` (event section, with a JSON example) and `docs/schema/events.schema.json` |
| A CLI command or flag | `docs/CLI.md` and the completions in `packaging/` |
| A config key | `packaging/kcd.example.toml` and the README if user-facing; refresh `internal/config/testdata/golden/` with `UPDATE_CONFIG_GOLDEN=1` for an intentional schema change |
| A KDE Connect packet type or capability | `docs/PROTOCOL_COMPAT.md`; `TestProtocolCompatMatrixCoversAllCapabilities` checks the matrix |
| Startup, invariants, plugin constructors | `AGENTS.md` |
| How a subsystem works | `docs/ARCHITECTURE.md` |

### Adding a plugin

Follow the checklist in [AGENTS.md → Plugin System](AGENTS.md#plugin-system).
In short: the plugin package, a config toggle, registration in
`internal/daemon/plugins.go`, the IPC route, the client method, the CLI
command, events, docs and tests.

---

## Commits and pull requests

**Commit messages** use [Conventional Commits](https://www.conventionalcommits.org/), lowercase and imperative, scoped to the area:

```
fix(sms): read Android's message id and keep omitted range fields omitted
feat(pair): add kcd pair --advertise-only for clients that cannot prompt
docs: correct share, pair and SMS range request shapes
```

Common types: `feat`, `fix`, `docs`, `perf`, `refactor`, `test`, `build`, `ci`, `chore`. Explain *why* in the body when it isn't obvious.

**Pull requests:**

- One logical change per PR. Split unrelated fixes.
- Describe the problem, the fix, how you tested it (including phone and app version for interop changes), and any compatibility impact.
- Make sure CI is green. Reviews focus on correctness, compatibility, security and the AGENTS.md rules.
- Keep the branch up to date with `main`. A maintainer will squash or merge.

**PR checklist**

- [ ] Tests added or updated; all CI checks pass locally
- [ ] `CGO_ENABLED=0` build is still static
- [ ] No breaking change to config, `devices.json`, IPC or CLI (or it's discussed and documented)
- [ ] Docs updated (table above)
- [ ] No secrets, device IDs or personal data in code, tests or logs

---

## License

kcd is MIT licensed ([LICENSE](LICENSE)). By contributing, you agree that your
contributions are released under the same license.
