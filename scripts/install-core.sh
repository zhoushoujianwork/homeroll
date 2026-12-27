#!/usr/bin/env bash
# Publish a locally built Core only after its macOS code signature is complete.
set -euo pipefail

signing_identity() {
  if [ -n "${DEV_SIGN_IDENTITY:-}" ]; then
    printf '%s\n' "$DEV_SIGN_IDENTITY"
    return
  fi
  security find-identity -v -p codesigning | awk -F'"' '
    /Developer ID Application:/ { developer = $2 }
    /Apple Development:/ { development = $2 }
    END { if (developer) print developer; else if (development) print development }
  '
}

if [ "${1:-}" = "--signing-identity" ] && [ "$#" = 1 ]; then
  signing_identity
  exit
fi
if [ "$#" != 2 ]; then
  echo "usage: $0 BUILT_CORE INSTALL_PATH" >&2
  exit 2
fi

source_binary="$1"
destination="$2"
destination_dir="$(dirname "$destination")"
mkdir -p "$destination_dir"
if [ -d "$destination" ]; then
  echo "Core install path is a directory: $destination" >&2
  exit 1
fi

# The staging file and the destination must share a filesystem. Never sign
# the live path, which launchers and existing processes can access at any time.
stage="$(mktemp -d "$destination_dir/.homeroll-core.XXXXXXXX")"
trap 'rm -rf -- "$stage"' EXIT
install -m 755 "$source_binary" "$stage/homeroll-core"
if [ "$(uname -s)" = "Darwin" ]; then
  identity="$(signing_identity)"
  codesign --force --sign "${identity:--}" --identifier com.homeroll.core "$stage/homeroll-core"
  codesign --verify --strict -R='identifier "com.homeroll.core"' "$stage/homeroll-core"
fi
mv -f -- "$stage/homeroll-core" "$destination"
