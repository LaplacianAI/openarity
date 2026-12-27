#!/bin/sh
# build.sh puts the app together: the window (app/, Swift), the program beneath it
# (cmd/openarity, Go), the engine of the small model, and what macOS wants to know of all
# of it. It needs no Xcode, only the Command Line Tools.
#
#   mac/scripts/build.sh [version]    makes mac/build/Openarity.app
#
# It is for Macs with an Apple chip, on whatever Mac it is built. ARCH=x86_64 is for an
# Intel Mac, to try it there, and has no engine.
#
# The engine is llama.cpp's own build, of one version and by its sum. It is got once.
# ENGINE=folder is for one that lies there already.
#
# It is signed with no identity, so macOS takes each build for another app and asks for
# Accessibility anew.
set -eu
cd "$(dirname "$0")/.."
version=${1:-0.0.0}
arch=${ARCH:-arm64}
app=build/Openarity.app
llama=b13636
sum=a594ef242938f86ce41a4bab8c958d1a3256e3db94d207e63050c40370c064b4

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
if [ "$arch" = arm64 ]; then
	from=${ENGINE:-build/llama}
	if [ -z "${ENGINE:-}" ]; then
		got=app/.build/llama-$llama.tar.gz
		is() { echo "$sum  $got" | shasum -a 256 -c -s 2>/dev/null; }
		is || curl -fsSL --retry 3 -o "$got" "https://github.com/ggml-org/llama.cpp/releases/download/$llama/llama-$llama-bin-macos-arm64.tar.gz"
		is || { echo "llama.cpp $llama is not the one this app was tried with" >&2; exit 1; }
		mkdir -p "$from"
		tar -xzf "$got" -C "$from" --strip-components 1
	fi
	engine=$app/Contents/Helpers/engine
	mkdir "$engine"
	for part in llama-server $(otool -L "$from/llama-server" | sed -n 's|.*@rpath/\([^ ]*\).*|\1|p'); do # and what it needs, of all that is there
		cp -L "$from/$part" "$engine/$part"
		codesign --force --sign - "$engine/$part"
	done
	cp "$from/LICENSE" "$app/Contents/Resources/llama.cpp LICENSE"
	if [ "$(uname -m)" = arm64 ]; then "$engine/llama-server" --version >/dev/null 2>&1 || { echo "the engine does not start" >&2; exit 1; }; fi
fi
sed "s/VERSION/$version/" app/Info.plist > "$app/Contents/Info.plist"
plutil -lint -s "$app/Contents/Info.plist"
codesign --force --sign - "$app/Contents/Helpers/openarity"
codesign --force --sign - "$app"
codesign --verify --strict --deep "$app"
echo "made mac/$app ($(du -sh "$app" | cut -f1 | tr -d ' '))"
