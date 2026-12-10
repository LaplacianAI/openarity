#!/bin/sh
# Builds the example FROM a sandbox image and checks the room the brain would
# get: its health check says the room contract, which the brain asks before
# using an own image, and the example's programs run as the room's user on a
# read-only root, as a provider runs it.
#
#   deployment/sandbox/examples/own-image/smoke.sh [base image]
#
# With no base, it builds this checkout's lite image first, so the contract
# checked is the one this checkout's brain needs.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../../.." && pwd)
base=${1:-}
if [ -z "$base" ]; then
	base=openarity-sandbox:own-image-smoke-base
	docker build -q -f "$root/deployment/sandbox/Dockerfile" -t "$base" "$root" >/dev/null
fi
image=openarity-sandbox:own-image-smoke
docker build -q --build-arg "BASE=$base" -t "$image" "$here" >/dev/null

want=$(sed -n 's/^[[:space:]]*Version = \([0-9][0-9]*\)$/\1/p' "$root/apps/sandbox/internal/contract/contract.go")
[ -n "$want" ] || { echo "smoke: cannot read the contract version" >&2; exit 1; }

name=own-image-smoke-$$
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
# An agent's workspace room, as a provider starts one; a command server's
# shim says the same contract on its own /healthz.
docker run -d --name "$name" --read-only --tmpfs /tmp \
	--tmpfs /home/sandbox:uid=10001 --tmpfs /workspace:uid=10001 \
	-e WORKSPACE_TOKEN=smoke -p 127.0.0.1::8080 \
	"$image" sandbox workspace --listen :8080 >/dev/null
port=$(docker port "$name" 8080/tcp | head -n1 | sed 's/.*://')

said=
for _ in $(seq 1 50); do
	said=$(curl -fsS -o /dev/null -D - -H "Authorization: Bearer smoke" \
		"http://127.0.0.1:$port/healthz" 2>/dev/null |
		tr -d '\r' | sed -n 's/^[Oo]penarity-[Rr]oom-[Cc]ontract: *//p') && [ -n "$said" ] && break
	sleep 0.2
done
if [ "$said" != "$want" ]; then
	echo "smoke: /healthz says contract '${said}', want ${want}" >&2
	exit 1
fi

docker exec "$name" sh -c '
	set -e
	[ "$(id -un)" = sandbox ]
	cd /tmp
	echo "digraph { a -> b }" | dot -Tsvg > g.svg
	qr "own image" > /dev/null
	svgo -q g.svg -o g.min.svg
	test -s g.min.svg
'
echo "smoke: ok: contract ${said}; dot, qr and svgo run as sandbox on a read-only root"
