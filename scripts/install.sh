#!/usr/bin/env bash
set -euo pipefail

# Source installer for developers cloning the AgyMate repository (Pure Rust + NSH).
# Compiles the release `agymate` CLI binary, installs it to ~/.local/bin/agymate,
# and delegates service/hooks/sidecar/plugin setup to `agymate setup`.

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${VERSION:-$(sed -n 's/^version = "\([^"]*\)"/\1/p' "${ROOT_DIR}/Cargo.toml" | head -n 1)}"
if [[ -z "${VERSION}" ]]; then
  echo "error: failed to read version from Cargo.toml" >&2
  exit 1
fi
GIT_COMMIT="$(git -C "${ROOT_DIR}" describe --tags --always --dirty 2>/dev/null || git -C "${ROOT_DIR}" rev-parse --short HEAD 2>/dev/null || echo dev)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
PREFIX_BIN="${AGYMATE_PREFIX_BIN:-${HOME}/.local/bin}"
INSTALL_BIN="${PREFIX_BIN}/agymate"

cd "${ROOT_DIR}"

if ! command -v cargo >/dev/null 2>&1; then
  echo "error: Rust toolchain (cargo) not found. Install from https://rustup.rs" >&2
  exit 1
fi

echo "==> [1/2] 编译并安装 AgyMate (${VERSION}+${GIT_COMMIT}, Pure Rust)"
mkdir -p bin "${PREFIX_BIN}"
AGYMATE_GIT_COMMIT="${GIT_COMMIT}" AGYMATE_BUILD_TIME="${BUILD_TIME}" cargo build --release -p agymate-cli
cp target/release/agymate bin/agymate

TMP_CLI="${PREFIX_BIN}/.agymate.new.$$"
trap 'rm -f "${TMP_CLI}"' EXIT
cp "bin/agymate" "${TMP_CLI}"
chmod 755 "${TMP_CLI}"
if [[ "$(uname -s)" == "Darwin" ]] && command -v codesign >/dev/null 2>&1; then
  SIGN_ID="${AGYMATE_CODESIGN_IDENTITY:--}"
  if [[ "${SIGN_ID}" == "-" ]]; then
    codesign --force --identifier io.agymate.cli --sign - "${TMP_CLI}" >/dev/null 2>&1 || echo "warn: ad-hoc codesign failed for ${TMP_CLI}" >&2
  else
    codesign --force --options runtime --timestamp --identifier io.agymate.cli --sign "${SIGN_ID}" "${TMP_CLI}"
  fi
fi
mv -f "${TMP_CLI}" "${INSTALL_BIN}"
trap - EXIT
echo "    已安装二进制: ${INSTALL_BIN}"

echo "==> [2/2] 执行自包含部署 (agymate setup)"
SETUP_ARGS=(setup --bin "${INSTALL_BIN}")
if [[ "$#" -gt 0 ]]; then
  SETUP_ARGS+=("$@")
fi
"${INSTALL_BIN}" "${SETUP_ARGS[@]}"
