#!/usr/bin/env bash
# Package an already signed and notarized app as the user-facing disk image.
set -euo pipefail
[[ "$(uname -s)" == Darwin && "${GITHUB_ACTIONS:-}" != true ]] || { printf '%s\n' 'Build Mac disk images locally on macOS' >&2; exit 1; }
app="$1"
output="$2"
identity="$3"
profile="${APPLE_NOTARY_PROFILE:-remocode-notary}"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
codesign --verify --deep --strict "$app"
xcrun stapler validate "$app"
mkdir "$work/image"
ditto "$app" "$work/image/reRoute.app"
ln -s /Applications "$work/image/Applications"
hdiutil create -volname reRoute -srcfolder "$work/image" -ov -format UDZO "$output"
codesign --force --timestamp --sign "$identity" "$output"
codesign --verify --strict "$output"
# Submit an identical private temporary copy: local preflight on an Intel DMG
# in the source directory can stall. Apple still validates the signed image.
notary_input="$work/$(basename "$output")"
cp "$output" "$notary_input"
xcrun notarytool submit "$notary_input" --keychain-profile "$profile" --force --no-s3-acceleration --wait --timeout 10m --output-format json > "$work/notary.json"
/usr/bin/plutil -extract status raw "$work/notary.json" | /usr/bin/grep -qx Accepted
xcrun stapler staple "$output"
xcrun stapler validate "$output"
hdiutil verify "$output"
printf 'Packaged %s\n' "$output"
