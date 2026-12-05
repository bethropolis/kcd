#!/bin/bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PACKAGE_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
REPO_ROOT="$(cd "${PACKAGE_DIR}/../.." && pwd)"
APP_BUNDLE="${1:-${REPO_ROOT}/dist/KCDBar.app}"

swift build -c release --package-path "${PACKAGE_DIR}" --product KCDBar
BUILD_DIR="$(swift build -c release --package-path "${PACKAGE_DIR}" --show-bin-path)"

install -d "${APP_BUNDLE}/Contents/MacOS"
install -d "${APP_BUNDLE}/Contents/Resources"
install -m 755 "${BUILD_DIR}/KCDBar" "${APP_BUNDLE}/Contents/MacOS/KCDBar"
install -m 644 "${PACKAGE_DIR}/Resources/Info.plist" "${APP_BUNDLE}/Contents/Info.plist"
install -m 644 "${PACKAGE_DIR}/Resources/AppIcon.icns" "${APP_BUNDLE}/Contents/Resources/AppIcon.icns"
codesign --force --sign - --timestamp=none "${APP_BUNDLE}"

printf 'Built %s\n' "${APP_BUNDLE}"
