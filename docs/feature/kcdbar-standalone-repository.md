# KCDBar Standalone Repository Split

## Goal

Extract the native macOS menu bar client into private GitHub repository
`faw7an/kcdbar`. Keep KDE Connect protocol support, the daemon, its installers,
and native macOS daemon integration in `faw7an/kcd`, the user's fork of
`bethropolis/kcd`.

KCDBar is an optional client. Users install the upstream `kcd` daemon
separately, then install KCDBar from its own repository. KCDBar must not build,
bundle, download, or install the daemon.

## Repository boundary

### Move to `faw7an/kcdbar`

- The complete Swift package currently at `macos/KCDBar/`: `Package.swift`,
  `Sources/KCDBar`, `Sources/KCDKit`, `Tests/KCDKitTests` and fixtures,
  `Resources/Info.plist`, `Resources/AppIcon.icns`, and build/install scripts.
- `scripts/install-kcdbar.sh`, adjusted to install from the new repository's
  rolling release and to allow a repository override.
- A KCDBar-only macOS GitHub Actions workflow. Run package tests, build and
  ad-hoc sign the app bundle, verify its icon and signature, create arm64 and
  x86_64 archives, generate checksums, and update a rolling prerelease after
  every push to `main`.
- KCDBar-specific README, `AGENTS.md`, `handoff.md`, `bridge.md`, daemon IPC
  compatibility notes, implementation reports, and useful app issue reports.

Preserve the Swift package's source/test history when practical. Do not include
Go daemon sources or build the daemon in the new workflow.

### Keep in `faw7an/kcd`

- The daemon, Go IPC server/client, protocol types, plugins, and all Go tests.
- macOS daemon support: Darwin-specific Go code, configuration, permissions,
  LaunchAgent, daemon installer, CLI, and daemon tests.
- The authoritative full `docs/IPC_PROTOCOL.md` and daemon configuration docs.
- SFTP implementation and its daemon lifecycle.

After KCDBar is present and verified in its own repo, remove its Swift package,
KCDBar installer, and KCDBar release jobs/assets from `faw7an/kcd`. Keep the
daemon's macOS support and daemon release matrix untouched. Update the root
README and `docs/MACOS_SUPPORT.md` to point users and future agents to
`faw7an/kcdbar`.

## Runtime contract

- KCDBar communicates with `kcd` through the daemon's Unix-socket IPC; it does
  not speak KDE Connect directly.
- The existing IPC client uses the macOS runtime socket path and supports the
  configured socket path in app settings. Preserve current behavior and wire
  compatibility.
- The daemon remains independently installable from the upstream Homebrew tap
  (`brew install bethropolis/tap/kcd`) or its existing source installer.
- Document the supported daemon version/IPC commands and events from
  `macos/KCDBar/Sources/KCDKit` and the authoritative IPC spec. Do not copy
  daemon implementation into the KCDBar repository.
- Keep the KCDBar icon and bundle metadata with the app.
- The app is ad-hoc signed and not notarized unless signing is separately
  configured; describe first-open behavior accurately.

## Build and test contract

In the standalone repo, the root should be the Swift package so the standard
commands are:

```sh
swift test -c release
./scripts/build-app.sh /tmp/KCDBar.app
codesign --verify --deep --strict /tmp/KCDBar.app
```

The release workflow must run package tests before making either app archive.
Build on native macOS arm64 and Intel runners. Include the KCDBar icon resource
and a checksum file in every rolling release. The installer must fetch the
matching architecture archive, verify its bundle signature, replace the
installed app safely, and open it. It must not install or start `kcd`.

Cover the existing deterministic `KCDKitTests` in CI. Native UI, Notification
Center permission, Login Item, menu bar, Accessibility, and physical-phone
checks remain manual macOS checks and must be listed in the KCDBar handoff and
review; do not report them as CI-tested.

## Agent communication across machines and repositories

Both repositories must have an `AGENTS.md` directing the next agent to read
`handoff.md`, then `bridge.md`, before acting. `bridge.md` is the durable
Codex-to-OpenCode conversation channel: preserve prior entries, append dated
instructions/findings, and make the newest entry explicit. Update `handoff.md`
with the active task, repository boundary, current branch/commit, verified
checks, and outstanding work. Keep implementation reports under
`docs/review/<feature>/IMPLEMENTATION.md` and unresolved actionable bugs under
`docs/features/issues/`. Before implementation/review, inspect those issue and
review directories. Cross-repo changes must link to the other repository's
brief/report instead of silently diverging copies.

## Acceptance checklist

- [ ] Private `faw7an/kcdbar` repo exists and contains the complete app package,
      tests, icon, installer, docs, and KCDBar-only release workflow.
- [ ] Standalone Swift tests and app bundle build pass; arm64 and Intel archives
      are produced by CI.
- [ ] Installer uses the standalone repo's release assets and does not install
      or start the daemon.
- [ ] README states users install `kcd` separately and explains the IPC
      relationship.
- [ ] App-specific handoff/bridge instructions work from a clean checkout on
      another machine.
- [ ] `faw7an/kcd` retains daemon-side macOS support and Go tests, removes
      duplicate KCDBar app/release files, and links to `faw7an/kcdbar`.
- [ ] Both repositories have current handoff and bridge notes with tested
      commands and remaining native verification.
