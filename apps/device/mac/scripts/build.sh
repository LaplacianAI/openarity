#!/bin/sh
# build.sh puts the app together: the window (app/, Swift), the program beneath it
# (cmd/openarity, Go), the engines of the small models, and what macOS wants to know of all
# of it. It needs no Xcode, only the Command Line Tools and cmake.
#
#   mac/scripts/build.sh [version]    makes mac/build/Openarity.app
#
# It is for Macs with an Apple chip, on whatever Mac it is built. ARCH=x86_64 is for an
# Intel Mac, to try it there, and has no engine but one that is given.
#
# What decides runs on llama.cpp's own build, of one version and by its sum. What hears
# runs on whisper.cpp, which gives no build for a Mac: it is built here, from one commit. So
# is audio.cpp, which reads out, with the few kinds of models that this app was tried with.
# Each is got once. ENGINE=folder, EAR=program and MOUTH=program are for those that lie there
# already.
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
whisper=v1.9.6
commit=96ec4d9823e9d0211944172da35f9f29134af990
audio=1a5ef27a9ebd4931c2317804be7e891934657364
kinds="pocket_tts;cohere_asr2;tinyasr" # none that needs eSpeak, whose licence is another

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

engine=$app/Contents/Helpers/engine
mkdir "$engine"
# puts lays a program among the engines, or what one needs.
puts() {
	cp -L "$1" "$engine/${1##*/}"
	codesign --force --sign - "$engine/${1##*/}"
}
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
	puts "$from/llama-server"
	for part in $(otool -L "$from/llama-server" | sed -n 's|.*@rpath/\([^ ]*\).*|\1|p'); do # what it needs, of all that is there
		puts "$from/$part"
	done
	cp "$from/LICENSE" "$app/Contents/Resources/llama.cpp LICENSE"
fi
cp ../internal/speech/silero/LICENSE "$app/Contents/Resources/Silero VAD LICENSE" # its model is in the program
if [ "$arch" = arm64 ] && [ -z "${EAR:-}" ]; then
	from=app/.build/whisper-$commit
	EAR=$from/build/bin/whisper-server
	if [ ! -x "$EAR" ]; then
		rm -rf "$from"
		git -c advice.detachedHead=false clone -q --depth 1 --branch "$whisper" https://github.com/ggml-org/whisper.cpp "$from"
		[ "$(git -C "$from" rev-parse HEAD)" = "$commit" ] || { echo "whisper.cpp $whisper is not the one this app was tried with" >&2; exit 1; }
		cmake -S "$from" -B "$from/build" -DCMAKE_BUILD_TYPE=Release -DCMAKE_OSX_ARCHITECTURES="$arch" -DCMAKE_OSX_DEPLOYMENT_TARGET=14.0 \
			-DBUILD_SHARED_LIBS=OFF -DGGML_NATIVE=OFF -DWHISPER_BUILD_TESTS=OFF >/dev/null
		cmake --build "$from/build" --target whisper-server -j "$(sysctl -n hw.ncpu)" >/dev/null
	fi
	cp "$from/LICENSE" "$app/Contents/Resources/whisper.cpp LICENSE"
fi
if [ -n "${EAR:-}" ]; then puts "$EAR"; fi
if [ "$arch" = arm64 ] && [ -z "${MOUTH:-}" ]; then
	from=app/.build/audio-$audio
	MOUTH=$from/audiocpp-server
	if [ ! -x "$MOUTH" ]; then
		rm -rf "$from"
		git init -q "$from"
		git -C "$from" fetch -q --depth 1 https://github.com/0xShug0/audio.cpp "$audio"
		git -C "$from" -c advice.detachedHead=false checkout -q FETCH_HEAD
		[ "$(git -C "$from" rev-parse HEAD)" = "$audio" ] || { echo "audio.cpp is not the one this app was tried with" >&2; exit 1; }
		# It gets nothing else by itself, neither now nor as it runs.
		cmake -S "$from" -B "$from/build" -DCMAKE_BUILD_TYPE=Release -DCMAKE_OSX_ARCHITECTURES="$arch" -DCMAKE_OSX_DEPLOYMENT_TARGET=14.0 \
			-DAUDIOCPP_DEPLOYMENT_BUILD=ON -DAUDIOCPP_MODEL_SET=custom "-DAUDIOCPP_MODELS=$kinds" -DAUDIOCPP_BUILD_NATIVE_MODEL_MANAGER=OFF \
			-DFETCHCONTENT_FULLY_DISCONNECTED=ON -DENGINE_ENABLE_METAL=ON -DENGINE_ENABLE_NATIVE_CPU=OFF -DENGINE_ENABLE_OPENMP=OFF >/dev/null
		cmake --build "$from/build" --target audiocpp_server -j "$(sysctl -n hw.ncpu)" >/dev/null
		cp "$from/build/bin/audiocpp_server" "$MOUTH"
		strip -x "$MOUTH"
	fi
	{
		cat "$from/LICENSE"
		for part in "$from"/external/*/LICENSE* "$from"/external/*/License; do
			[ ! -f "$part" ] || { printf '\n\n%s\n\n' "$(basename "$(dirname "$part")")"; cat "$part"; }
		done
	} > "$app/Contents/Resources/audio.cpp LICENSE"
fi
if [ -n "${MOUTH:-}" ]; then puts "$MOUTH"; fi
if [ "$arch" = "$(uname -m)" ]; then # each starts, with all it needs
	for one in "$engine"/*-server; do
		[ ! -e "$one" ] || "$one" --help >/dev/null 2>&1 || { echo "${one##*/} does not start" >&2; exit 1; }
	done
fi
sed "s/VERSION/$version/" app/Info.plist > "$app/Contents/Info.plist"
plutil -lint -s "$app/Contents/Info.plist"
codesign --force --sign - "$app/Contents/Helpers/openarity"
codesign --force --sign - "$app"
codesign --verify --strict --deep "$app"
echo "made mac/$app ($(du -sh "$app" | cut -f1 | tr -d ' '))"
