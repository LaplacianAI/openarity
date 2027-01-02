#!/bin/sh
# build.sh puts the app together: the window (app/, Swift), the program beneath it
# (cmd/openarity, Go), the engines of the small models, and what macOS wants to know of all
# of it. It needs no Xcode, only the Command Line Tools and cmake.
#
#   mac/scripts/build.sh [version]    makes mac/build/Openarity.app, which dmg.sh puts on a disk image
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
kinds="pocket_tts;cohere_asr2" # what reads out, and an ear for Indian English that comes next. None needs eSpeak, whose licence is another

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
# licences are that of audio.cpp, whose source is in a folder, and those of what is in it.
licences() {
	cat "$1/LICENSE"
	for part in "$1"/external/*/LICENSE* "$1"/external/libyaml/License "$1"/external/sentencepiece/third_party/*/LICENSE; do
		[ ! -f "$part" ] || { printf '\n\n%s\n\n' "$(basename "$(dirname "$part")")"; cat "$part"; }
	done
	src=$1/src/framework # the rest stands within its own sources
	printf '\n\npocketfft\n\n' && sed '/^\*\//q' "$src/audio/detail/speech_fft_internal.h"
	printf '\n\ncppjieba and jieba\n\n' && sed -n '/^\/\//!q;p' "$src/text/pronunciation/jieba_segmenter.cpp"
	printf '\n\nWanaKana\n\n' && sed '/^\*\//q' "$src/text/transliteration/japanese_kana.cpp"
	printf '\n\npypinyin\n\n' && cat "$1/docs/framework/pypinyin-LICENSE.txt"
	printf '\n\nllama_tokenizer is from llama.cpp (MIT, see llama.cpp LICENSE)\n'
	printf '\n\ntranscribe.cpp (MIT, as above), NeMo-Speech.cpp, OpenCC and fermion-research (Apache 2.0, as at the top)\n\n'
	grep -h Copyright "$src/audio/kaldi_fbank.cpp" "$src/decoders/ctc_host_decoder.cpp"
	grep -h OpenCC "$src/text/chinese_variant_data.inc"
	grep -h -A1 fermion-research "$src/decoders/hotword_decoder.cpp"
	printf '\n\nUnicode CLDR (Unicode-DFS-2016, https://www.unicode.org/copyright.html; an earlier form is under utf8proc above)\n\n'
	grep -h 'Copyright.*Unicode' "$src/text/TN/hindi.cpp"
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
	# What is built of it, and how. It gets nothing else by itself, neither now nor as it runs.
	set -- -DCMAKE_BUILD_TYPE=Release -DCMAKE_OSX_ARCHITECTURES="$arch" -DCMAKE_OSX_DEPLOYMENT_TARGET=14.0 \
		-DAUDIOCPP_DEPLOYMENT_BUILD=ON -DAUDIOCPP_MODEL_SET=custom "-DAUDIOCPP_MODELS=$kinds" -DAUDIOCPP_BUILD_NATIVE_MODEL_MANAGER=OFF \
		-DFETCHCONTENT_FULLY_DISCONNECTED=ON -DENGINE_ENABLE_METAL=ON -DENGINE_ENABLE_ANE=OFF -DENGINE_ENABLE_NATIVE_CPU=OFF \
		-DENGINE_ENABLE_OPENMP=OFF -DGGML_OPENMP=OFF
	from=app/.build/audio-$(echo "$audio bare $*" | shasum -a 256 | cut -c1-16) # built otherwise it is another one
	MOUTH=$from/audiocpp-server
	if [ ! -x "$MOUTH" ]; then
		rm -rf "$from"
		git init -q "$from"
		git -C "$from" fetch -q --depth 1 https://github.com/0xShug0/audio.cpp "$audio"
		git -C "$from" -c advice.detachedHead=false checkout -q FETCH_HEAD
		[ "$(git -C "$from" rev-parse HEAD)" = "$audio" ] || { echo "audio.cpp is not the one this app was tried with" >&2; exit 1; }
		# Its own window and demo voices would be within it, unused and without their licences. With
		# no window it has a line in its place. A voice may not be empty.
		rm "$from/webui/native/dist/index.html"
		for voice in "$from"/webui/native/demo_voices/*.wav; do printf 0 >"$voice"; done
		cmake -S "$from" -B "$from/build" "$@" >/dev/null
		cmake --build "$from/build" --target audiocpp_server -j "$(sysctl -n hw.ncpu)" >/dev/null
		licences "$from" >"$from/LICENSES"
		cp "$from/build/bin/audiocpp_server" "$MOUTH.new"
		strip -x "$MOUTH.new"
		mv "$MOUTH.new" "$MOUTH" # all of it, or none
	fi
	cp "$from/LICENSES" "$app/Contents/Resources/audio.cpp LICENSE"
fi
if [ -n "${MOUTH:-}" ]; then puts "$MOUTH"; fi
if [ "$arch" = "$(uname -m)" ]; then # each starts, with all it needs
	for one in "$engine"/*-server; do
		[ ! -e "$one" ] || "$one" --help >/dev/null 2>&1 || { echo "${one##*/} does not start" >&2; exit 1; }
	done
fi
sed "s/VERSION/$version/" app/Info.plist > "$app/Contents/Info.plist"
plutil -lint -s "$app/Contents/Info.plist"
# Who gets the app gets the licences of all that is in it.
cp ../../../LICENSE "$app/Contents/Resources/Openarity LICENSE"
head -1 licences/engines.txt | grep -q "llama.cpp $llama and whisper.cpp $whisper\.$" || { echo "licences/engines.txt is of other engines than these" >&2; exit 1; }
cp licences/engines.txt "$app/Contents/Resources/llama.cpp and whisper.cpp parts LICENSES"
{
	printf 'Go\n\n' && cat "$(go env GOROOT)/LICENSE"
	for part in $(go version -m "$app/Contents/Helpers/openarity" | awk '$1 == "dep" { print $2 }'); do
		case $part in github.com/LaplacianAI/*) continue ;; esac # as the app itself
		printf '\n\n%s\n\n' "$part" && cat "$(go list -m -f '{{.Dir}}' "$part")/LICENSE"
	done
} >"$app/Contents/Resources/Go LICENSES"
codesign --force --sign - "$app/Contents/Helpers/openarity"
codesign --force --sign - "$app"
codesign --verify --strict --deep "$app"
echo "made mac/$app ($(du -sh "$app" | cut -f1 | tr -d ' '))"
