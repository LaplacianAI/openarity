#!/bin/sh
# build.sh puts the app together: the window (app/, Swift), the program beneath it
# (cmd/openarity, Go) and what macOS wants to know of both. It needs no Xcode, only the
# Command Line Tools.
#
#   mac/scripts/build.sh [version]    makes mac/build/Openarity.app
#
# It is signed with no identity, so macOS takes each build for another app and asks for
# Accessibility anew.
set -eu
cd "$(dirname "$0")/.."
version=${1:-0.0.0}
app=build/Openarity.app

swift build --package-path app -c release
made=$(swift build --package-path app -c release --show-bin-path)
rm -rf build
mkdir -p "$app/Contents/MacOS" "$app/Contents/Helpers" "$app/Contents/Resources" build/Openarity.iconset
CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o "$app/Contents/Helpers/openarity" ./cmd/openarity
cp "$made/Openarity" "$app/Contents/MacOS/Openarity"
"$made/Drawn" build/Openarity.iconset
iconutil -c icns build/Openarity.iconset -o "$app/Contents/Resources/Openarity.icns"
rm -r build/Openarity.iconset
sed "s/VERSION/$version/" app/Info.plist > "$app/Contents/Info.plist"
plutil -lint -s "$app/Contents/Info.plist"
codesign --force --sign - "$app/Contents/Helpers/openarity"
codesign --force --sign - "$app"
codesign --verify --strict --deep "$app"
echo "made mac/$app ($(du -sh "$app" | cut -f1 | tr -d ' '))"
