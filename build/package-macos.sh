#!/usr/bin/env bash
# Developer ID signing and notarization are mandatory for public macOS archives.
set -euo pipefail
if [[ "$(uname -s)" != Darwin ]]; then printf '%s\n' 'macOS packages must be built on macOS' >&2; exit 1; fi
[[ "${GITHUB_ACTIONS:-}" != true ]] || { printf '%s\n' 'Mac packages must be built locally, outside GitHub Actions' >&2; exit 1; }
# Reuse local developer credentials without exporting private keys or passwords.
APPLE_NOTARY_PROFILE="${APPLE_NOTARY_PROFILE:-remocode-notary}"
if [[ -z "${MACOS_SIGN_IDENTITY:-}" ]]; then
  identities=$(security find-identity -v -p codesigning | /usr/bin/grep '"Developer ID Application:' || true)
  count=$(printf '%s\n' "$identities" | /usr/bin/grep -c '"Developer ID Application:' || true)
  [[ "$count" == 1 ]] || { printf '%s\n' 'Set MACOS_SIGN_IDENTITY to one valid Developer ID Application identity' >&2; exit 1; }
  MACOS_SIGN_IDENTITY="${identities#*\"}"
  MACOS_SIGN_IDENTITY="${MACOS_SIGN_IDENTITY%\"*}"
fi
for name in VERSION MACOS_SIGN_IDENTITY; do
  test -n "${!name:-}" || { printf 'Missing %s for signed macOS release\n' "$name" >&2; exit 1; }
done
notary_auth=(--keychain-profile "$APPLE_NOTARY_PROFILE")
version=$(node build/release.mjs validate-version "$VERSION")
arch=$(go env GOARCH)
case "$arch" in arm64|amd64) ;; *) printf 'Unsupported macOS architecture: %s\n' "$arch" >&2; exit 1;; esac
make app VERSION="$version"
# Asset catalogs are shipped with the source; no simulator SDK or runtime is used.
codesign --force --options runtime --timestamp --sign "$MACOS_SIGN_IDENTITY" reRoute.app
codesign --verify --deep --strict reRoute.app
mkdir -p dist
archive="dist/reroute-darwin-$arch.zip"
ditto -c -k --sequesterRsrc --keepParent reRoute.app "$archive"
receipt=$(mktemp)
trap 'rm -f "$receipt"' EXIT
xcrun notarytool submit "$archive" "${notary_auth[@]}" --no-s3-acceleration --wait --timeout 10m --output-format json > "$receipt"
/usr/bin/plutil -extract status raw "$receipt" | /usr/bin/grep -qx Accepted
xcrun stapler staple reRoute.app
xcrun stapler validate reRoute.app
# ZIP is only an intermediate Apple submission; distribute a signed disk image.
bash build/create-dmg.sh reRoute.app "dist/reroute-darwin-$arch.dmg" "$MACOS_SIGN_IDENTITY"
rm "$archive"
