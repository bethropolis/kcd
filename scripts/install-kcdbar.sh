#!/bin/bash
set -euo pipefail

REPOSITORY="${KCD_GITHUB_REPOSITORY:-faw7an/kcd}"
RELEASE_TAG="main-latest"

case "$(uname -s)" in
    Darwin) ;;
    *) echo "KCDBar requires macOS." >&2; exit 1 ;;
esac

case "$(uname -m)" in
    arm64) ARCH="arm64" ;;
    x86_64) ARCH="x86_64" ;;
    *) echo "Unsupported Mac architecture: $(uname -m)" >&2; exit 1 ;;
esac

ASSET="KCDBar-macos-${ARCH}.zip"
URL="https://github.com/${REPOSITORY}/releases/download/${RELEASE_TAG}/${ASSET}"
TEMP_DIR="$(mktemp -d)"
DESTINATION="${HOME}/Applications/KCDBar.app"
STAGED_APP="${HOME}/Applications/.KCDBar.app.$$.tmp"
BACKUP_APP="${HOME}/Applications/.KCDBar.app.$$.backup"

cleanup() {
    rm -rf "${TEMP_DIR}" "${STAGED_APP}"
}
trap cleanup EXIT

mkdir -p "${HOME}/Applications"
curl --fail --location --retry 3 --silent --show-error "${URL}" -o "${TEMP_DIR}/${ASSET}"
ditto -x -k "${TEMP_DIR}/${ASSET}" "${TEMP_DIR}"

if [[ ! -d "${TEMP_DIR}/KCDBar.app" ]]; then
    echo "Release archive did not contain KCDBar.app." >&2
    exit 1
fi

ditto "${TEMP_DIR}/KCDBar.app" "${STAGED_APP}"
codesign --verify --deep --strict "${STAGED_APP}"

if [[ -e "${DESTINATION}" ]]; then
    mv "${DESTINATION}" "${BACKUP_APP}"
    if ! mv "${STAGED_APP}" "${DESTINATION}"; then
        mv "${BACKUP_APP}" "${DESTINATION}"
        exit 1
    fi
    rm -rf "${BACKUP_APP}"
else
    mv "${STAGED_APP}" "${DESTINATION}"
fi

echo "Installed ${DESTINATION}"
open "${DESTINATION}"
