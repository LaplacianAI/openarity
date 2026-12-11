#!/bin/sh
# Builds the example FROM a sandbox image and starts its room as sandboxd
# does (another user than the image's, no capabilities, a read-only root, a
# noexec /tmp), then checks what the brain checks: the room's health check
# says a room contract at least the brain's. Then it runs the example's
# programs in the room. For your own image, replace the commands in the last
# docker exec with your programs' own.
#
#   deployment/sandbox/examples/own-image/smoke.sh [base image]
#
# With no base, it builds this checkout's lite image first.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../../.." && pwd)
tag=own-image-smoke-$$
name=$tag
base=${1:-}
built=""

cleanup() {
	docker rm -fv "$name" >/dev/null 2>&1 || true
	# shellcheck disable=SC2086 # the tags are known to have no spaces
	[ -z "$built" ] || docker rmi $built >/dev/null 2>&1 || true
}
trap cleanup EXIT
trap 'exit 1' INT TERM

ran=""
fail() {
	echo "smoke: $*" >&2
	# The room's log, once there is a room; both streams, as its programs log to stderr.
	[ -z "$ran" ] || docker logs "$name" >&2 2>&1 || true
	exit 1
}

if [ -z "$base" ]; then
	base=openarity-sandbox:$tag-base
	docker build -q -f "$root/deployment/sandbox/Dockerfile" -t "$base" "$root" >/dev/null
	built=$base
fi
image=openarity-sandbox:$tag
docker build -q --build-arg "BASE=$base" -t "$image" "$here" >/dev/null
built="$built $image"

# The least contract the brain asks of an own image's room: sandbox.RoomContract.
need=$(sed -n 's/^[[:space:]]*RoomContract[[:space:]]*= \([0-9][0-9]*\)$/\1/p' \
	"$root/apps/brain/internal/sandbox/sandbox.go")
[ -n "$need" ] || fail "cannot read the brain's RoomContract"

# The flags are sandboxd's, as deployment/sandbox/standard/measure.sh keeps them.
docker run -d --name "$name" --read-only --user 65534:65534 \
	--cap-drop ALL --security-opt no-new-privileges \
	--tmpfs /tmp:rw,noexec,nosuid,nodev \
	--tmpfs /home/sandbox:rw,exec,nosuid,nodev,uid=65534,gid=65534,mode=0700 \
	-v /workspace -e HOME=/home/sandbox \
	-e WORKSPACE_TOKEN=smoke -p 127.0.0.1::8080 \
	"$image" sandbox workspace --listen :8080 >/dev/null
ran=1
port=$(docker port "$name" 8080/tcp | head -n1 | sed 's/.*://')
[ -n "$port" ] || fail "the room published no port; it did not start"

said=""
tries=0
while [ "$tries" -lt 50 ]; do
	said=$(curl -fsS -o /dev/null -D - "http://127.0.0.1:$port/healthz" 2>/dev/null |
		tr -d '\r' | sed -n 's/^[Oo]penarity-[Rr]oom-[Cc]ontract: *//p') || said=""
	[ -n "$said" ] && break
	tries=$((tries + 1))
	sleep 1
done
if [ -z "$said" ]; then
	if curl -fsS -o /dev/null "http://127.0.0.1:$port/healthz" 2>/dev/null; then
		fail "the room answers but says no room contract: its image is older than the contract, want at least $need"
	fi
	fail "the room never answered its health check"
fi
case $said in *[!0-9]*) fail "the room says contract '$said', not a number" ;; esac
[ "$said" -ge "$need" ] || fail "the room says contract $said, the brain needs at least $need"

docker exec -w /workspace "$name" sh -ec '
	echo "digraph { a -> b }" | dot -Tsvg > g.svg
	qr "own image" > /dev/null
	svgo -q g.svg -o g.min.svg
	test -s g.min.svg
' || fail "the example's programs did not run in the room"
echo "smoke: ok: contract $said (the brain needs $need); dot, qr and svgo run in a room as sandboxd starts one"
