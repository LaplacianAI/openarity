#!/bin/sh
# build.sh puts the app together: the window (app/, Swift), the program beneath it
# (cmd/openarity, Go) and what macOS wants to know of both. It needs no Xcode, only the
# Command Line Tools.
#
#   mac/scripts/build.sh [version]    makes mac/build/Openarity.app
#
# It is for Macs with an Apple chip, on whatever Mac it is built. ARCH=x86_64 is for an
# Intel Mac, to try it there.
#
# It is signed with no identity, so macOS takes each build for another app and asks for
# Accessibility anew.
set -eu
cd "$(dirname "$0")/.."
version=${1:-0.0.0}
arch=${ARCH:-arm64}
app=build/Openarity.app

swift build --package-path app -c release --arch "$arch"
made=$(swift build --package-path app -c release --arch "$arch" --show-bin-path)
rm -rf build
mkdir -p "$app/Contents/MacOS" "$app/Contents/Helpers" "$app/Contents/Resources" build/Openarity.iconset
CGO_ENABLED=1 GOOS=darwin GOARCH=$([ "$arch" = x86_64 ] && echo amd64 || echo "$arch") go build -trimpath -ldflags "-s -w" -o "$app/Contents/Helpers/openarity" ./cmd/openarity
cp "$made/Openarity" "$app/Contents/MacOS/Openarity"
if [ "$arch" = "$(uname -m)" ]; then
	"$made/Drawn" build/Openarity.iconset
else # that one does not run here
	swift run --package-path app Drawn build/Openarity.iconset
fi
iconutil -c icns build/Openarity.iconset -o "$app/Contents/Resources/Openarity.icns"
rm -r build/Openarity.iconset
sed "s/VERSION/$version/" app/Info.plist > "$app/Contents/Info.plist"
plutil -lint -s "$app/Contents/Info.plist"
codesign --force --sign - "$app/Contents/Helpers/openarity"
codesign --force --sign - "$app"
codesign --verify --strict --deep "$app"
echo "made mac/$app ($(du -sh "$app" | cut -f1 | tr -d ' '))"
