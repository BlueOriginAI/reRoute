#!/usr/bin/env bash
# Verify locally built archives before sending them to the draft release.
set -euo pipefail
[[ "$(uname -s)" == Darwin ]] || { printf '%s\n' 'Mac verification requires macOS' >&2; exit 1; }
dir="$(cd "$1" && pwd)"
version="$2"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for arch in arm64 amd64; do
  native="$arch"
  [[ "$arch" != amd64 ]] || native=x86_64
  mkdir "$work/$arch"
  image="$dir/reroute-darwin-$arch.dmg"
  codesign --verify --strict "$image"
  xcrun stapler validate "$image"
  hdiutil verify "$image"
  hdiutil attach -readonly -nobrowse -mountpoint "$work/$arch" "$image"
  trap 'hdiutil detach "$work/$arch" >/dev/null 2>&1 || true; rm -rf "$work"' EXIT
  app="$work/$arch/reRoute.app"
  codesign --verify --deep --strict "$app"
  details=$(codesign -dvv "$app" 2>&1)
  printf '%s\n' "$details" | /usr/bin/grep -q '^Authority=Developer ID Application:'
  printf '%s\n' "$details" | /usr/bin/grep -q '^TeamIdentifier=F2VPRQXFH4$'
  spctl --assess --type execute "$app"
  xcrun stapler validate "$app"
  [[ "$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$app/Contents/Info.plist")" == "$version" ]]
  binary="$app/Contents/MacOS/reroute"
  [[ "$(lipo -archs "$binary")" == "$native" ]]
  [[ "$(go tool buildid "$binary")" == "reroute-$version-$3-clean" ]]
  hdiutil detach "$work/$arch"
  trap 'rm -rf "$work"' EXIT
done
