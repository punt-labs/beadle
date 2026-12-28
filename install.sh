#!/bin/sh
# Install beadle-email — MCP server for email communication via Proton Bridge.
# Usage: curl -fsSL https://raw.githubusercontent.com/punt-labs/beadle/main/install.sh | sh
set -eu

# --- Colors (disabled when not a terminal) ---
if [ -t 1 ]; then
  BOLD='\033[1m' GREEN='\033[32m' YELLOW='\033[33m' NC='\033[0m'
else
  BOLD='' GREEN='' YELLOW='' NC=''
fi

info() { printf '%b▶%b %s\n' "$BOLD" "$NC" "$1"; }
ok()   { printf '  %b✓%b %s\n' "$GREEN" "$NC" "$1"; }
warn() { printf '  %b!%b %s\n' "$YELLOW" "$NC" "$1"; }
fail() { printf '  %b✗%b %s\n' "$YELLOW" "$NC" "$1"; exit 1; }

VERSION="0.17.0"
REPO="punt-labs/beadle"
BINARY="beadle-email"
INSTALL_DIR="$HOME/.local/bin"
MARKETPLACE_REPO="punt-labs/claude-plugins"
MARKETPLACE_NAME="punt-labs"

# install_binary SRC DEST: replace DEST by rename, never by writing into an
# existing file. SRC is usually on another filesystem (a mktemp dir), where a
# bare mv falls back to copying over DEST in place; on macOS that leaves a
# binary the kernel SIGKILLs on launch (stale cached code signature for the
# reused inode). Stage in DEST's directory (same filesystem), then rename.
install_binary() {
  _ib_staged=$(mktemp "$2.XXXXXX") || fail "Failed to create a temp file next to $2"
  if ! { cp "$1" "$_ib_staged" && chmod 755 "$_ib_staged" && mv -f "$_ib_staged" "$2"; }; then
    rm -f "$_ib_staged"
    fail "Failed to install binary to $2"
  fi
}

# `install.sh --install-local SRC DEST` runs only the install step, so the
# Makefile's test-install target can exercise it without a download.
if [ "${1:-}" = "--install-local" ]; then
  [ "$#" -eq 3 ] || fail "usage: install.sh --install-local SRC DEST"
  install_binary "$2" "$3"
  exit 0
fi

# --- Step 1: Prerequisites ---

info "Checking prerequisites..."

if command -v claude >/dev/null 2>&1; then
  ok "claude CLI found"
else
  fail "'claude' CLI not found. Install Claude Code first: https://docs.anthropic.com/en/docs/claude-code"
fi

if command -v git >/dev/null 2>&1; then
  ok "git found"
else
  fail "'git' not found. Install git first: https://git-scm.com/downloads"
fi

if command -v curl >/dev/null 2>&1; then
  ok "curl found"
else
  fail "'curl' not found. Install curl first."
fi

# --- Step 2: Detect platform ---

info "Detecting platform..."

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$OS" in
  darwin) ;;
  linux)  ;;
  *)      fail "Unsupported OS: $OS (only darwin and linux are supported)" ;;
esac

case "$ARCH" in
  x86_64)  ARCH="amd64" ;;
  aarch64) ARCH="arm64" ;;
  arm64)   ;;
  *)       fail "Unsupported architecture: $ARCH (only amd64 and arm64 are supported)" ;;
esac

ASSET="${BINARY}-${OS}-${ARCH}"
ok "$OS/$ARCH"

# --- Step 3: Download binary ---

info "Downloading $BINARY v$VERSION..."

DOWNLOAD_URL="https://github.com/$REPO/releases/download/v${VERSION}/$ASSET"
CHECKSUMS_URL="https://github.com/$REPO/releases/download/v${VERSION}/checksums.txt"

TMPDIR_DL="$(mktemp -d)"
cleanup() { rm -rf "$TMPDIR_DL"; }
trap cleanup EXIT INT TERM

curl --proto "=https" -fsSL "$DOWNLOAD_URL" -o "$TMPDIR_DL/$ASSET" || fail "Failed to download $DOWNLOAD_URL"
curl --proto "=https" -fsSL "$CHECKSUMS_URL" -o "$TMPDIR_DL/checksums.txt" || fail "Failed to download checksums"
ok "downloaded"

# --- Step 4: Verify checksum ---

info "Verifying checksum..."

MATCH_COUNT="$(grep -cF "  $ASSET" "$TMPDIR_DL/checksums.txt" || true)"
if [ "$MATCH_COUNT" -ne 1 ]; then
  fail "Expected exactly 1 checksum for $ASSET, found $MATCH_COUNT"
fi
EXPECTED="$(grep -F "  $ASSET" "$TMPDIR_DL/checksums.txt" | awk '{print $1}')"

if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL="$(sha256sum "$TMPDIR_DL/$ASSET" | awk '{print $1}')"
elif command -v shasum >/dev/null 2>&1; then
  ACTUAL="$(shasum -a 256 "$TMPDIR_DL/$ASSET" | awk '{print $1}')"
else
  fail "Neither sha256sum nor shasum found — cannot verify download integrity"
fi

if [ "$ACTUAL" != "$EXPECTED" ]; then
  fail "Checksum mismatch: expected $EXPECTED, got $ACTUAL"
fi
ok "SHA256 verified"

# --- Step 5: Install binary ---

info "Installing to $INSTALL_DIR..."

mkdir -p "$INSTALL_DIR" || fail "Failed to create $INSTALL_DIR"
install_binary "$TMPDIR_DL/$ASSET" "$INSTALL_DIR/$BINARY"
ok "$INSTALL_DIR/$BINARY"

if ! command -v "$BINARY" >/dev/null 2>&1; then
  warn "$INSTALL_DIR is not on your PATH"
  warn "Add this to your shell profile: export PATH=\"\$HOME/.local/bin:\$PATH\""
fi

# --- Step 6: Register marketplace ---

info "Registering Punt Labs marketplace..."

if claude plugin marketplace list < /dev/null 2>/dev/null | grep -q "$MARKETPLACE_NAME"; then
  ok "marketplace already registered"
  claude plugin marketplace update "$MARKETPLACE_NAME" < /dev/null 2>/dev/null || true
else
  claude plugin marketplace add "$MARKETPLACE_REPO" < /dev/null || fail "Failed to register marketplace"
  ok "marketplace registered"
fi

# --- Step 7: Install plugin ---

info "Installing beadle plugin..."

USE_HTTPS=0
if ! ssh -n -o StrictHostKeyChecking=yes -o BatchMode=yes -o ConnectTimeout=5 -T git@github.com 2>&1 | grep -q "successfully authenticated"; then
  warn "SSH auth to GitHub unavailable, using HTTPS fallback"
  USE_HTTPS=1
fi

PLUGIN_INSTALLED=0
# Uninstall first so re-running install.sh actually upgrades. `claude plugin
# install` is a no-op when the plugin is already cached at any version, so
# without this, users stay on whatever version they first installed forever.
# Pattern: biff/install.sh, quarry/install.sh, vox/install.sh.
#
# Detection: query the plugin list before attempting uninstall. Skipping
# uninstall on a fresh machine avoids a spurious failure path; surfacing
# uninstall failures on upgrades lets the user act rather than silently
# staying pinned to the old version.
PLUGIN_IS_INSTALLED=0
if claude plugin list < /dev/null 2>/dev/null | grep -q "beadle"; then
  PLUGIN_IS_INSTALLED=1
fi

if [ "$PLUGIN_IS_INSTALLED" = "1" ]; then
  if ! claude plugin uninstall "beadle@$MARKETPLACE_NAME" < /dev/null; then
    printf 'error: failed to uninstall existing beadle plugin\n' >&2
    printf 'Manual remediation:\n' >&2
    printf '  claude plugin uninstall beadle@%s\n' "$MARKETPLACE_NAME" >&2
    printf 'If that also fails, remove the plugin directory manually and re-run install.sh.\n' >&2
    exit 1
  fi
  ok "existing plugin uninstalled"
fi

# Install the plugin. The HTTPS fallback rewrites the SSH clone URL via
# per-invocation GIT_CONFIG_* env vars passed to `env` as separate arguments —
# no word-splitting of a single string, so the invocation is shellcheck-clean.
plugin_install_ok=0
if [ "$USE_HTTPS" = "1" ]; then
  if env GIT_CONFIG_COUNT=1 \
         GIT_CONFIG_KEY_0="url.https://github.com/.insteadOf" \
         GIT_CONFIG_VALUE_0="git@github.com:" \
         claude plugin install "beadle@$MARKETPLACE_NAME" --scope user < /dev/null; then
    plugin_install_ok=1
  fi
elif claude plugin install "beadle@$MARKETPLACE_NAME" --scope user < /dev/null; then
  plugin_install_ok=1
fi

if [ "$plugin_install_ok" = "1" ]; then
  ok "beadle plugin installed"
  PLUGIN_INSTALLED=1
else
  warn "Failed to install plugin (install manually: claude plugin install beadle@$MARKETPLACE_NAME)"
fi

# --- Step 8: Register MCP server (standalone fallback only) ---
# The beadle plugin's plugin.json declares the "email" mcpServer — that is the
# single automatic MCP registration. A standalone server is registered ONLY
# when the plugin install failed, so the two never coexist. This mirrors
# `beadle-email install`: no standalone add while the plugin is the source.

if [ "$PLUGIN_INSTALLED" = "0" ]; then
  info "Plugin unavailable — registering standalone MCP server (fallback)..."
  # remove-before-add at USER scope: idempotent, and refreshes a stale binary
  # path in the USER-scope entry rather than leaving it. The `-s user` remove
  # does NOT touch a project-scope entry — that drift is surfaced by
  # `beadle-email doctor` (mcp_scope), not healed here. Matches
  # `beadle-email install --standalone` so both entry points do the same thing.
  claude mcp remove -s user "$BINARY" < /dev/null >/dev/null 2>&1 || true
  claude mcp add -s user "$BINARY" -- "$INSTALL_DIR/$BINARY" serve < /dev/null || fail "Failed to register MCP server"
  ok "standalone MCP server registered (user scope)"
fi

# --- Step 9: Verify ---

info "Verifying installation..."

if command -v "$BINARY" >/dev/null 2>&1; then
  ok "$BINARY $(command -v "$BINARY")"
elif [ -x "$INSTALL_DIR/$BINARY" ]; then
  ok "$INSTALL_DIR/$BINARY (not yet on PATH)"
else
  fail "$BINARY not found after installation"
fi

# --- Step 10: Health check ---

info "Running doctor..."

doctor_rc=0
if command -v "$BINARY" >/dev/null 2>&1; then
  "$BINARY" doctor || doctor_rc=$?
elif [ -x "$INSTALL_DIR/$BINARY" ]; then
  "$INSTALL_DIR/$BINARY" doctor || doctor_rc=$?
fi

# --- Done ---

if [ "$doctor_rc" -eq 0 ]; then
  printf '\n%b%b%s v%s is ready!%b\n\n' "$GREEN" "$BOLD" "$BINARY" "$VERSION" "$NC"
else
  printf '\n%b%b%s installed but doctor reported issues.%b\n\n' "$YELLOW" "$BOLD" "$BINARY" "$NC"
  info "Next steps:"
  printf '\n'
  if [ "$OS" = "darwin" ]; then
    printf '  Store your Proton Bridge password:\n'
    printf "    security add-generic-password -s beadle -a imap-password -w '%bYOUR_BRIDGE_PASSWORD%b'\n\n" "$BOLD" "$NC"
    printf '  Store your Resend API key (for external email):\n'
    printf "    security add-generic-password -s beadle -a resend-api-key -w '%bYOUR_RESEND_KEY%b'\n\n" "$BOLD" "$NC"
    printf '  Store your GPG passphrase:\n'
    printf "    security add-generic-password -s beadle -a gpg-passphrase -w '%bYOUR_GPG_PASSPHRASE%b'\n\n" "$BOLD" "$NC"
  else
    printf '  Store your Proton Bridge password:\n'
    printf '    mkdir -p ~/.punt-labs/beadle/secrets\n'
    printf "    printf '%%s' '%bYOUR_BRIDGE_PASSWORD%b' > ~/.punt-labs/beadle/secrets/imap-password\n" "$BOLD" "$NC"
    printf '    chmod 600 ~/.punt-labs/beadle/secrets/imap-password\n\n'
    printf '  Store your Resend API key (for external email):\n'
    printf "    printf '%%s' '%bYOUR_RESEND_KEY%b' > ~/.punt-labs/beadle/secrets/resend-api-key\n" "$BOLD" "$NC"
    printf '    chmod 600 ~/.punt-labs/beadle/secrets/resend-api-key\n\n'
    printf '  Store your GPG passphrase:\n'
    printf "    printf '%%s' '%bYOUR_GPG_PASSPHRASE%b' > ~/.punt-labs/beadle/secrets/gpg-passphrase\n" "$BOLD" "$NC"
    printf '    chmod 600 ~/.punt-labs/beadle/secrets/gpg-passphrase\n\n'
  fi
  printf '  Then verify: %s doctor\n\n' "$BINARY"
fi
printf 'Restart Claude Code to activate.\n\n'
