#!/usr/bin/env bash
# Build homeroll-core and install the RollMori AI plugin for Antigravity, Claude Code, and Codex.
#   ./install-plugin.sh [--only claude,agy,codex] [--copy] [--skip-build] [--dry-run]
set -euo pipefail

MARK=".homeroll-plugin"
only="" copy=0 skip_build=0 dry=0
while [ $# -gt 0 ]; do
  case "$1" in
    --only) only="$2"; shift 2 ;;
    --copy) copy=1; shift ;;
    --skip-build) skip_build=1; shift ;;
    --dry-run) dry=1; shift ;;
    -h|--help) sed -n '2,3p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done

home="${HOMEROLL_HOME:-$HOME}"
bin_dir="$home/.local/bin"
bin_path="$bin_dir/homeroll-core"
shared_skills="$home/.agents/skills"
agy_plugins="$home/.gemini/config/plugins"

run() { if [ "$dry" = 1 ]; then echo "+ $*"; else "$@"; fi; }
wanted() { [ -z "$only" ] || case ",$only," in *",$1,"*) return 0 ;; *) return 1 ;; esac; }

here="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd -P)"
plugin_src="$here/plugins/homeroll"
skill_src="$plugin_src/skills/homeroll"
version="$(sed -n 's/^  version: "\(.*\)"/\1/p' "$skill_src/SKILL.md" | head -1)"

# 0. Build & install portable Go Core binary (and macOS PhotoKit helper) to ~/.local/bin
if [ "$skip_build" = 0 ]; then
  run mkdir -p "$bin_dir"
  if [ "$dry" = 1 ]; then
    echo "+ build in a temporary directory and run scripts/install-core.sh for $bin_path"
  else
    build_dir="$(mktemp -d "${TMPDIR:-/tmp}/homeroll-plugin.XXXXXXXX")"
    trap 'rm -rf -- "$build_dir"' EXIT
    (cd "$here/core" && go build -o "$build_dir/homeroll-core" ./cmd/homeroll-core)
    "$here/scripts/install-core.sh" "$build_dir/homeroll-core" "$bin_path"
  fi
  echo "installed core binary: $bin_path"

  if [ "$(uname -s)" = "Darwin" ] && command -v swiftc >/dev/null 2>&1; then
    helper_path="$bin_dir/homeroll-apple-photos"
    if [ "$dry" = 1 ]; then
      echo "+ swiftc -O $here/helpers/apple-photos/Sources/main.swift -o $helper_path"
    else
      swiftc -O "$here/helpers/apple-photos/Sources/main.swift" -o "$helper_path"
    fi
    echo "installed macOS PhotoKit helper: $helper_path"
  fi
fi

# 1. Shared skill in ~/.agents/skills/homeroll (Codex native + source for Claude symlink)
if wanted "codex" || wanted "claude"; then
  real_skill="$shared_skills/homeroll"
  run mkdir -p "$shared_skills"
  run rm -rf "$real_skill.new"
  run cp -R "$skill_src" "$real_skill.new"
  [ "$dry" = 1 ] || echo "$version" > "$real_skill.new/$MARK"
  run rm -rf "$real_skill"
  run mv "$real_skill.new" "$real_skill"
  echo "installed agents skill: $real_skill ($version)"

  if wanted "claude"; then
    if [ -d "$home/.claude" ]; then
      claude_dest="$home/.claude/skills/homeroll"
      run mkdir -p "$home/.claude/skills"
      run rm -rf "$claude_dest"
      if [ "$copy" = 1 ]; then run cp -R "$real_skill" "$claude_dest"; else run ln -s "$real_skill" "$claude_dest"; fi
      echo "installed claude skill: $claude_dest"
    else
      echo "skipped  claude: $home/.claude not found"
    fi
  fi
fi

# 2. Native Antigravity plugin in ~/.gemini/config/plugins/homeroll
if wanted "agy"; then
  if [ -d "$home/.gemini/config" ]; then
    agy_dest="$agy_plugins/homeroll"
    run mkdir -p "$agy_plugins"
    run rm -rf "$agy_dest.new"
    run cp -R "$plugin_src" "$agy_dest.new"
    if [ "$dry" = 0 ]; then
      echo "$version" > "$agy_dest.new/$MARK"
    fi
    run rm -rf "$agy_dest"
    run mv "$agy_dest.new" "$agy_dest"
    echo "installed agy plugin: $agy_dest ($version)"
  else
    echo "skipped  agy: $home/.gemini/config not found"
  fi
fi
