#!/bin/sh
# build.sh puts the app together: the window (app/, Swift), the program beneath it
# (cmd/openarity, Go), the engines of the small models, and what macOS wants to know of all
# of it. It needs no Xcode, only the Command Line Tools and cmake.
#
#   mac/scripts/build.sh [1.2.3-beta.4]    makes mac/build/Openarity.app, which dmg.sh puts on a disk image
#
# It is for Macs with an Apple chip, on whatever Mac it is built. ARCH=x86_64 is for an
# Intel Mac, to try it there, and has no engine but one that is given.
#
# What decides runs on llama.cpp, what hears on whisper.cpp, and what reads out on audio.cpp,
# with the few kinds of models that this app was tried with. Each is built here, once, from one
# commit. ENGINE=program, EAR=program and MOUTH=program are for those that lie there already.
#
# It is signed with no identity, so macOS takes each build for another app and asks for
# Accessibility anew.
set -eu
cd "$(dirname "$0")/.."
version=${1:-0.0.0}
numbers=${version%%-*} # all that macOS takes for a version
beta=999               # a version that is no beta comes after all of its betas
case $version in *-beta.*) beta=${version##*-beta.} ;; esac
arch=${ARCH:-arm64}
app=build/Openarity.app
llama=b13636
llamacommit=20ec61bb6296e42c27a8fb0e95baf6e7792897f0
whisper=v1.9.6
commit=96ec4d9823e9d0211944172da35f9f29134af990
audio=1a5ef27a9ebd4931c2317804be7e891934657364
kinds="pocket_tts;cohere_asr2" # what reads out, and an ear for Indian English that comes next. None needs eSpeak, whose licence is another

swift build --package-path app -c release --arch "$arch"
made=$(swift build --package-path app -c release --arch "$arch" --show-bin-path)
rm -rf build
mkdir -p "$app/Contents/MacOS" "$app/Contents/Helpers" "$app/Contents/Resources" build/Openarity.iconset
CGO_ENABLED=1 GOOS=darwin GOARCH=$([ "$arch" = x86_64 ] && echo amd64 || echo "$arch") go build -trimpath -ldflags "-s -w -X main.released=$version" -o "$app/Contents/Helpers/openarity" ./cmd/openarity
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
if [ "$arch" = arm64 ] && [ -z "${ENGINE:-}" ]; then
	# Its own build has a web page in it, which the app never shows, with logos that are not for every use. So
	# it is built here, with no page and no way to fetch one or a model.
	set -- -DCMAKE_BUILD_TYPE=Release -DCMAKE_OSX_ARCHITECTURES="$arch" -DCMAKE_OSX_DEPLOYMENT_TARGET=14.0 -DBUILD_SHARED_LIBS=OFF \
		-DLLAMA_BUILD_NUMBER="${llama#b}" -DLLAMA_BUILD_UI=OFF -DLLAMA_USE_PREBUILT_UI=OFF -DLLAMA_OPENSSL=OFF -DLLAMA_BUILD_TESTS=OFF \
		-DLLAMA_BUILD_EXAMPLES=OFF -DLLAMA_BUILD_APP=OFF -DGGML_NATIVE=OFF -DGGML_METAL_EMBED_LIBRARY=ON -DGGML_OPENMP=OFF
	from=app/.build/llama-$(echo "$llamacommit bare $*" | shasum -a 256 | cut -c1-16) # built otherwise it is another one
	ENGINE=$from/llama-server
	if [ ! -x "$ENGINE" ]; then
		rm -rf "$from"
		git -c advice.detachedHead=false clone -q --depth 1 --branch "$llama" https://github.com/ggml-org/llama.cpp "$from"
		[ "$(git -C "$from" rev-parse HEAD)" = "$llamacommit" ] || { echo "llama.cpp $llama is not the one this app was tried with" >&2; exit 1; }
		cmake -S "$from" -B "$from/build" "$@" >/dev/null
		cmake --build "$from/build" --target llama-server -j "$(sysctl -n hw.ncpu)" >/dev/null
		strip -x -o "$ENGINE.new" "$from/build/bin/llama-server"
		mv "$ENGINE.new" "$ENGINE" # all of it, or none
	fi
	cp "$from/LICENSE" "$app/Contents/Resources/llama.cpp LICENSE"
fi
if [ -n "${ENGINE:-}" ]; then puts "$ENGINE"; fi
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
sed -e "s/VERSION/$numbers/" -e "s/BUILD/${numbers%.*}.$((${numbers##*.} * 1000 + beta))/" app/Info.plist > "$app/Contents/Info.plist"
plutil -lint -s "$app/Contents/Info.plist"
# Who gets the app gets the licences of all that is in it.
cp ../../../LICENSE "$app/Contents/Resources/Openarity LICENSE"
head -1 licences/engines.txt | grep -q "llama.cpp $llama and whisper.cpp $whisper\.$" || { echo "licences/engines.txt is of other engines than these" >&2; exit 1; }
cp licences/engines.txt "$app/Contents/Resources/llama.cpp and whisper.cpp parts LICENSES"
has=$(go version -m "$app/Contents/Helpers/openarity") # by itself, so that the build ends where this fails
parts=$(echo "$has" | awk '$1 == "dep" { print $2 }')
[ -n "$parts" ] || { echo "nothing is known of what is built into the program" >&2; exit 1; }
{
	printf 'Go\n\n' && cat "$(go env GOROOT)/LICENSE"
	for part in $parts; do
		case $part in github.com/LaplacianAI/*) continue ;; esac # as the app itself
		printf '\n\n%s\n\n' "$part" && cat "$(go list -m -f '{{.Dir}}' "$part")/LICENSE"
	done
} >"$app/Contents/Resources/Go LICENSES"
codesign --force --sign - "$app/Contents/Helpers/openarity"
codesign --force --sign - "$app"
codesign --verify --strict --deep "$app"
echo "made mac/$app ($(du -sh "$app" | cut -f1 | tr -d ' '))"
