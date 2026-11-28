#!/usr/bin/env bash

beadle_regular_marker() {
  [[ -f "$1" && ! -L "$1" ]]
}

beadle_repo_enabled() {
  local root punt
  root=$(git -C "${CLAUDE_PROJECT_DIR:-$PWD}" rev-parse --show-toplevel 2>/dev/null) || return 1
  punt="$root/.punt-labs"
  if beadle_regular_marker "$punt/beadle/opt-out" || beadle_regular_marker "$punt/local/beadle/disabled"; then
    return 1
  fi
  beadle_regular_marker "$punt/beadle/enabled" || beadle_regular_marker "$punt/local/beadle/enabled" || return 1
  command -v beadle-email >/dev/null 2>&1
}
