#!/bin/sh
# dmg.sh puts mac/build/Openarity.app on a disk image, as people get it, and looks at what came of it.
#
#   mac/scripts/dmg.sh 1.2.3-beta.4    makes mac/build/Openarity-1.2.3-beta.4.dmg, and its sum beside it
#
# Nobody has signed it, so macOS opens it only once its person allows it. How is in open.txt, which is on
# the image as well.
set -eu
cd "$(dirname "$0")/.."
version=${1:?which version?}
app=build/Openarity.app
out=build/Openarity-$version.dmg
fails() { echo "$1" >&2; exit 1; }
echo "$version" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+(-beta\.[0-9]+)?' || fails "$version is no version, as 1.2.3-beta.4 is"

[ -d "$app" ] || fails "there is no $app: make app"
is=$(plutil -extract CFBundleShortVersionString raw "$app/Contents/Info.plist")
[ "$is" = "${version%%-*}" ] || fails "$app is version $is, and not ${version%%-*}"
for one in MacOS/Openarity Helpers/openarity Helpers/engine/llama-server Helpers/engine/whisper-server Helpers/engine/audiocpp-server; do
	[ "$(lipo -archs "$app/Contents/$one" 2>/dev/null)" = arm64 ] || fails "$one is missing, or for another chip than Apple's"
done

attached=
work=$(mktemp -d)
ends() {
	[ -z "$attached" ] || hdiutil detach -quiet -force "$work/on"
	rm -rf "$work"
}
trap ends EXIT
mkdir "$work/has" "$work/on"
ditto "$app" "$work/has/Openarity.app"
ln -s /Applications "$work/has/Applications"
cp scripts/open.txt "$work/has/How to open it.txt"
hdiutil create -quiet -ov -volname Openarity -fs HFS+ -format UDZO -srcfolder "$work/has" "$work/made.dmg"

# What is on it is the app, whole.
hdiutil attach -quiet -readonly -nobrowse -noautoopen -mountpoint "$work/on" "$work/made.dmg"
attached=yes
codesign --verify --strict --deep "$work/on/Openarity.app"
diff -r "$app" "$work/on/Openarity.app" || fails "the app on the image is another one"
[ -s "$work/on/How to open it.txt" ] && [ "$(readlink "$work/on/Applications")" = /Applications ] || fails "the image is not whole"
mv "$work/made.dmg" "$out" # all of it, or none
(cd build && shasum -a 256 "${out##*/}" >"${out##*/}.sha256")
echo "made mac/$out ($(du -h "$out" | cut -f1 | tr -d ' '))"
