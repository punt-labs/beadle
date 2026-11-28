#!/usr/bin/env bash

beadle_repo_enabled() {
  local root punt
  root=$(git -C "${CLAUDE_PROJECT_DIR:-$PWD}" rev-parse --show-toplevel 2>/dev/null) || return 1
  punt="$root/.punt-labs"
  [[ ! -f "$punt/beadle/opt-out" && ! -f "$punt/local/beadle/disabled" ]] || return 1
  [[ -f "$punt/beadle/enabled" || -f "$punt/local/beadle/enabled" ]] || return 1
  command -v beadle-email >/dev/null 2>&1
}
