#!/usr/bin/env bash
set -euo pipefail

INSTALL_SERVICE=true
for arg in "$@"; do
  case "$arg" in
    --no-service) INSTALL_SERVICE=false ;;
    --no-nautilus) ;;
    --help|-h)
      printf 'Usage: %s [--no-service]\n' "$(basename "$0")"
      exit 0 ;;
    *) printf 'Unknown argument: %s\n' "$arg" >&2; exit 1 ;;
  esac
done

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
BIN_DIR="${HOME}/.local/bin"
CONFIG_DIR="${XDG_CONFIG_HOME:-${HOME}/.config}/kcd"
STATE_DIR="${XDG_STATE_HOME:-${HOME}/.local/state}/kcd"
DOWNLOAD_DIR="${HOME}/Downloads/kcd"
PLIST_DIR="${HOME}/Library/LaunchAgents"
LOG_DIR="${HOME}/Library/Logs/kcd"
PLIST_PATH="${PLIST_DIR}/io.github.bethropolis.kcd.plist"
LABEL="io.github.bethropolis.kcd"
UID_VALUE="$(id -u)"

VERSION="$(git -C "$REPO_ROOT" describe --tags --exact-match HEAD 2>/dev/null || printf dev)"
COMMIT="$(git -C "$REPO_ROOT" rev-parse --short HEAD 2>/dev/null || printf unknown)"
DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

if [[ -d "${REPO_ROOT}/cmd/kcd" ]]; then
  command -v go >/dev/null 2>&1 || { printf 'Go 1.26+ is required.\n' >&2; exit 1; }
  GO_VERSION="$(go version | awk '{print $3}' | tr -d 'go')"
  IFS='.' read -r GO_MAJOR GO_MINOR _ <<< "${GO_VERSION}"
  if (( GO_MAJOR < 1 || (GO_MAJOR == 1 && GO_MINOR < 26) )); then
    printf 'Go %s is too old; kcd requires Go 1.26+.\n' "$GO_VERSION" >&2
    exit 1
  fi
  mkdir -p "${REPO_ROOT}/bin"
  (
    cd "${REPO_ROOT}"
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" -o "${REPO_ROOT}/bin/kcd" ./cmd/kcd
  )
  SOURCE_BINARY="${REPO_ROOT}/bin/kcd"
elif [[ -f "${REPO_ROOT}/kcd" ]]; then
  SOURCE_BINARY="${REPO_ROOT}/kcd"
else
  printf 'Run this installer from a kcd source checkout or extracted macOS archive.\n' >&2
  exit 1
fi

mkdir -p "${BIN_DIR}" "${CONFIG_DIR}" "${STATE_DIR}" "${DOWNLOAD_DIR}"
if [[ ! -f "${CONFIG_DIR}/kcd.toml" ]]; then
  install -m 644 "${REPO_ROOT}/packaging/kcd.example.toml" "${CONFIG_DIR}/kcd.toml"
fi

if [[ "${INSTALL_SERVICE}" == true ]]; then
  launchctl bootout "gui/${UID_VALUE}/${LABEL}" 2>/dev/null || true
fi

install -m 755 "${SOURCE_BINARY}" "${BIN_DIR}/kcd"

if [[ "${INSTALL_SERVICE}" == true ]]; then
  mkdir -p "${PLIST_DIR}" "${LOG_DIR}"
  xml_sed_value() {
    local value="$1"
    value="${value//&/\&amp;}"
    value="${value//</\&lt;}"
    value="${value//>/\&gt;}"
    value="${value//\"/\&quot;}"
    printf '%s' "$value" | sed 's/[\\|&]/\\&/g'
  }
  plist_tmp="$(mktemp "${PLIST_DIR}/.kcd.XXXXXX")"
  sed \
    -e "s|@KCD_BINARY@|$(xml_sed_value "${BIN_DIR}/kcd")|g" \
    -e "s|@KCD_HOME@|$(xml_sed_value "${HOME}")|g" \
    -e "s|@KCD_LOG_DIR@|$(xml_sed_value "${LOG_DIR}")|g" \
    -e "s|@KCD_PATH@|$(xml_sed_value "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:${BIN_DIR}")|g" \
    "${REPO_ROOT}/packaging/io.github.bethropolis.kcd.plist" > "${plist_tmp}"
  plutil -lint "${plist_tmp}"
  chmod 644 "${plist_tmp}"
  mv "${plist_tmp}" "${PLIST_PATH}"
  launchctl bootstrap "gui/${UID_VALUE}" "${PLIST_PATH}"
fi

printf 'Installed kcd at %s\n' "${BIN_DIR}/kcd"
printf 'SFTP uses the native WebDAV backend by default; macFUSE and SSHFS are not required.\n'
if [[ "${INSTALL_SERVICE}" == true ]]; then
  printf 'LaunchAgent loaded: %s\n' "${LABEL}"
else
  printf 'Start the daemon with: %s/kcd daemon\n' "${BIN_DIR}"
fi
