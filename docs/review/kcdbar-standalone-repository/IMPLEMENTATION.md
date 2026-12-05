# KCDBar Standalone Repository Split

## Result

KCDBar is maintained in private [`faw7an/kcdbar`](https://github.com/faw7an/kcdbar).
That repository owns the Swift menu bar app, KCDKit IPC client, app tests and
fixtures, app icon and bundle resources, installer, app-specific documentation,
and the KCDBar release workflow. Its initial commit is
[`a4c959e`](https://github.com/faw7an/kcdbar/commit/a4c959ebc75f74c7fda2eef03154d1af655336d2),
created from the `macos/KCDBar` subtree with history preserved.

This repository continues to own the daemon, Go IPC implementation and tests,
protocol, CLI, plugins, daemon installers, LaunchAgent, and native macOS daemon
support. KCDBar communicates with the separately installed daemon over its
Unix socket. The daemon's full IPC protocol remains authoritative here; the app
repo contains an app-facing compatibility summary.

The standalone repo is private. GitHub access must be granted to each user who
needs the source or release assets. Its installer uses authenticated `gh`
access, selects the current CPU architecture, validates SHA-256 and the app
signature, installs and opens KCDBar, and does not install or start `kcd`.

## Validation

- The app repository's local Swift package tests passed: 67 tests in 10 suites.
- The standalone app bundle built and passed strict ad-hoc signature
  verification locally; the icon resource and plist were checked.
- GitHub Actions run
  [47563637979](https://github.com/faw7an/kcdbar/actions/runs/47563637979)
  passed on native macOS arm64 and x86_64 runners, including Swift tests and app
  packaging. The publish job created `main-latest` with both architecture
  archives and `checksums.txt`.
- Follow-up app documentation push commit `33ff8ca` also passed both native
  architecture jobs and republished the private `main-latest` release.
- Latest daemon handoff commit `8caf862` passed release workflow run
  [47565372684](https://github.com/faw7an/kcd/actions/runs/47565372684). The
  release includes Linux and macOS daemon archives plus checksums, with no
  KCDBar assets.
- Latest app handoff commit `d217957` passed workflow run
  [47565382930](https://github.com/faw7an/kcdbar/actions/runs/47565382930).
  Private `main-latest` contains `KCDBar-macos-arm64.zip`,
  `KCDBar-macos-x86_64.zip`, and `checksums.txt`.
- The follow-up DMG workflow and `v0.1.0` release are documented in the
  [KCDBar DMG report](https://github.com/faw7an/kcdbar/blob/main/docs/review/kcdbar-versioned-dmg-releases/IMPLEMENTATION.md).
  Its main and tagged workflows passed on arm64 and x86_64.
- Daemon split commit
  [`3d11627`](https://github.com/faw7an/kcd/commit/3d116277305bda0ba322cc62db8b011e05170cf9)
  passed CI run
  [47564339245](https://github.com/faw7an/kcd/actions/runs/47564339245) and
  main release run
  [47564339191](https://github.com/faw7an/kcd/actions/runs/47564339191): Go
  tests, lint, GoReleaser config validation, Darwin tests, integration tests,
  and static builds passed. The daemon `main-latest` release now contains only
  daemon archives and checksums; the two stale KCDBar zip assets were removed.
- Physical phone, menu bar, Login Item, Accessibility, and notification
  presentation checks remain in the KCDBar repository's `docs/MACOS_TESTING.md`
  and issue queue.

## Filesystem boundary

The daemon repo removes the duplicate `macos/KCDBar` tree, its app installer,
KCDBar feature/review records and UI issues. Cross-cutting SFTP issue 006 stays
here because mount ownership and lifecycle are daemon behavior. User-owned logo
artwork and screenshots are not part of this extraction and must remain
unstaged.
