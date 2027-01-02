#!/usr/bin/env bash
#
# The only thing CI may run on the staging server.
#
# It is installed as an SSH forced command (see README.md), so the key CI
# holds cannot open a shell, forward a port or run anything but this file.
# What CI asked for arrives in SSH_ORIGINAL_COMMAND as plain words; nothing
# here passes them to a shell, and each is checked against a pattern before
# it is used.
#
#   deploy main  sha-<40 hex>  sha256:<64 hex>    the newest main; takes the
#                                                 slot only if main holds it
#   deploy pr-<n> pr-<n>       sha256:<64 hex>    a labelled pull request;
#                                                 takes the slot
#   release <n>                                   the pull request closed: the
#                                                 slot returns to main if it
#                                                 held it
#   status                                        what holds the slot
#
# Staging is one slot because the server is small: authentik, OpenBao,
# SeaweedFS, Postgres and FalkorDB run once, and only migrate, brain and
# worker are replaced. SearXNG and the browser, when the server's .env opts
# into them, are started if they are not running and otherwise left alone.
#
# Main and every pull request share one database, so the teams, agents and
# channels made on staging are there whatever is deployed. A pull request's
# migrations therefore land in it. That is safe to swap back from: goose
# skips a migration it has no file for, so main's brain runs over a schema a
# step ahead, and applies its own newer ones regardless. Not across one that
# deployment/README.md lists under "Upgrade notes": an older brain writes what
# that schema refuses, so main must hold it too. What stays is the
# tables of a pull request that was never merged, which on staging is a fair
# price for not losing its data.
#
# The image is always pinned by digest. A tag can be moved after CI read it;
# a digest cannot.
#
# It can also be run by hand on the server, with the same words as arguments.
#
# Over SSH, the caller is a CI job, and a public repository publishes its
# log to anyone. So what compose, curl and the brain print - addresses,
# container names, migration output - goes to deploy.log beside the state,
# and the caller is told only the outcome. By hand, everything is shown.

set -euo pipefail

REPO_DIR=${OPENARITY_STAGING_REPO:-$HOME/openarity}
STATE_DIR=${OPENARITY_STAGING_STATE:-$HOME/.openarity-staging}
DEPLOYMENT=$REPO_DIR/deployment

# Until the output is redirected, 3 and 4 are simply stdout and stderr.
exec 3>&1 4>&2
quiet=0

say() { printf '%s\n' "$*"; }
# The outcome, which the caller sees as well as the log.
tell() {
	say "$*"
	if [ "$quiet" = 1 ]; then say "$*" >&3; fi
}
# A step that failed while the deploy went on, which the caller sees as well
# as the log. Over SSH the caller's log is public: fixed text only, never what
# compose, curl or the brain printed. CI's deploy step reads each warning: line
# as an annotation for the run's summary.
warn() {
	say "warning: $*" >&2
	if [ "$quiet" = 1 ]; then say "warning: $*" >&4; fi
}
refuse() {
	say "refused: $*" >&2
	if [ "$quiet" = 1 ]; then say "refused: $*; deploy.log on the server has the output" >&4; fi
	exit 2
}
# Anything set -e stops on, which refuse did not already explain.
on_exit() {
	local code=$?
	if [ "$quiet" = 1 ] && [ "$code" -ne 0 ] && [ "$code" -ne 2 ]; then
		say "failed with exit $code; deploy.log on the server has the output" >&4
	fi
}
trap on_exit EXIT

if [ -n "${SSH_ORIGINAL_COMMAND:-}" ]; then
	read -r -a words <<<"$SSH_ORIGINAL_COMMAND"
else
	words=("$@")
fi
[ "${#words[@]}" -ge 1 ] || refuse "no command"

# The files `make staging` composes, in the same order, so a deploy runs the
# stack an operator would get by hand.
files=(
	-f "$DEPLOYMENT/docker-compose.yml"
	-f "$DEPLOYMENT/docker-compose.authentik.yml"
	-f "$DEPLOYMENT/docker-compose.image.yml"
	-f "$DEPLOYMENT/docker-compose.openbao.yml"
	-f "$DEPLOYMENT/docker-compose.objects.yml"
)
# SearXNG is the server's to opt into, by setting SEARXNG_SECRET in .env: its
# overlay refuses to start without one. The overlay is also what puts the
# worker on SearXNG's network, so once it is opted into, every deploy has to
# include it or the recreated worker can no longer reach it.
searxng=0
if grep -Eq "^SEARXNG_SECRET=[^\"'[:space:]]" "$DEPLOYMENT/.env" 2>/dev/null; then
	files+=(-f "$DEPLOYMENT/docker-compose.searxng.yml")
	searxng=1
fi
# A browser for the team's runs is the server's to opt into, by naming one
# with BROWSER_STACK in .env: lightpanda, headless-shell, browserless or
# steel. Its overlay puts the worker on its network, as SearXNG's does, so
# once it is opted into, every deploy has to include it.
browser=
case "$(sed -n 's/^BROWSER_STACK=\([a-z-]*\).*/\1/p' "$DEPLOYMENT/.env" 2>/dev/null)" in
lightpanda | headless-shell | browserless | steel)
	browser=$(sed -n 's/^BROWSER_STACK=\([a-z-]*\).*/\1/p' "$DEPLOYMENT/.env")
	files+=(-f "$DEPLOYMENT/docker-compose.$browser.yml")
	;;
esac
# The logs are the server's to opt into too, by setting GRAFANA_ADMIN_PASSWORD
# in .env. They change no brain service, so a deploy only starts them if they
# are not running, and never interrupts what is being read.
grafana=0
if grep -Eq "^GRAFANA_ADMIN_PASSWORD=[^\"'[:space:]]" "$DEPLOYMENT/.env" 2>/dev/null; then
	files+=(-f "$DEPLOYMENT/docker-compose.logs.yml")
	grafana=1
fi
# WhatsApp's role is the server's to opt into, with WHATSAPP_ENABLED=1 in
# .env. It runs the brain's image, so a deploy replaces it with the brain.
profiles=(--profile brain)
brains=(brain worker)
if grep -Eq "^WHATSAPP_ENABLED=1([[:space:]]|$)" "$DEPLOYMENT/.env" 2>/dev/null; then
	profiles+=(--profile whatsapp)
	brains+=(whatsapp)
fi
# Where an MCP server's sign-in sends the browser back: the dashboard's
# origin. start-docker.sh writes it into .env from HTTPS_HOST, but a server
# set up before sign-in existed never ran that again, so a deploy derives it
# the same way when .env has none. Exported, it is what compose interpolates.
if ! grep -Eq "^OPENARITY_PUBLIC_URL=[^\"'[:space:]]" "$DEPLOYMENT/.env" 2>/dev/null; then
	https_host=$(sed -n 's/^HTTPS_HOST=//p' "$DEPLOYMENT/.env" 2>/dev/null | tail -n 1 | tr -d "\"'[:space:]")
	if [ -n "$https_host" ]; then
		export OPENARITY_PUBLIC_URL="https://$https_host"
	fi
fi
compose() {
	docker compose --project-directory "$DEPLOYMENT" "${files[@]}" "${profiles[@]}" "$@"
}

psql_postgres() {
	compose exec -T postgres psql -U postgres -d postgres -v ON_ERROR_STOP=1 -tAc "$1"
}

# The one database, whatever holds the slot. Named rather than left to the
# compose default, so a .env that sets OPENARITY_DATABASE cannot move it.
DATABASE=openarity

# The API's address as compose published it, so this works whatever BIND_ADDR
# and API_PORT the server's .env chose.
wait_healthy() {
	local address
	address=$(compose port brain 21120)
	address=${address/0.0.0.0/127.0.0.1}
	for _ in $(seq 1 60); do
		if curl -fsS -o /dev/null "http://$address/healthz"; then
			return 0
		fi
		sleep 2
	done
	compose logs --tail 40 brain >&2
	refuse "the brain did not answer /healthz within two minutes"
}

# OpenBao keeps the brain's policy as it was when OpenBao was provisioned,
# and a brain whose policy-brain.hcl has grown since is refused the new
# paths: a team's sandbox key, for one, saved as "the secret store is
# unavailable". So the policy is written again before every swap, as
# `make bao-policy` does, from this checkout, which is main's: a pull request
# cannot widen what the brain may reach. A policy is checked by name on every
# request, so the running brain's token has it at once. The root token goes
# to the container through the environment, never on a command line.
write_policy() {
	local keys=$DEPLOYMENT/openbao/keys/init-keys.json
	[ -f "$keys" ] || refuse "no OpenBao keys at $keys; run make bao-init on the server"
	command -v jq >/dev/null || refuse "jq is needed to read OpenBao's root token"
	BAO_TOKEN=$(jq -r .root_token "$keys") compose exec -T \
		-e BAO_ADDR=http://127.0.0.1:8200 -e BAO_TOKEN openbao \
		bao policy write brain /openbao/config/policy-brain.hcl \
		|| refuse "OpenBao did not take the brain's policy; the brain was not replaced"
}

# Each network the worker shares with a pinned service gives it addresses
# only from its ip_range. A network made before its overlay set one has none,
# and Compose cannot add it while the worker is on the network: the deploy
# would fail at that service's up, after the migration, with the reason only
# in this log. So it is refused before anything is pulled, saying what to do.
# A network not made yet is fine: the up makes it with the range.
need_ip_range() {
	local key=$1 net
	net=$(compose config --format json | jq -r --arg k "$key" '.networks[$k].name')
	docker network inspect "$net" >/dev/null 2>&1 || return 0
	docker network inspect -f '{{json .IPAM.Config}}' "$net" | jq -e 'any(.[]; .IPRange)' >/dev/null \
		|| refuse "the $net network predates its ip_range; take the one-time step in deployment/README.md, under A browser, then deploy again"
}

# Migrate this database with this image, then replace brain and worker, and
# WhatsApp's role when it runs.
#
# --no-deps on both, because nothing else is to be touched: recreating
# Postgres, authentik or OpenBao for a deploy would drop every session and
# make a brain swap a restart of the whole server. A failed migration stops
# here, with the old brain still serving.
switch() {
	local slot=$1 tag=$2 digest=$3

	export BRAIN_TAG="$tag@$digest" OPENARITY_DATABASE="$DATABASE"
	write_policy
	if [ "$searxng" = 1 ]; then
		need_ip_range search
	fi
	if [ -n "$browser" ]; then
		need_ip_range "browser-$browser"
	fi
	compose pull migrate "${brains[@]}"
	compose run --rm --no-deps migrate || refuse "the migration of $DATABASE failed; the brain was not replaced"
	# Started, not recreated: running already, it is left alone, so a deploy
	# never interrupts a search in flight, but for one that changes its
	# settings, which it reads only as it starts.
	if [ "$searxng" = 1 ]; then
		SEARXNG_SETTINGS_SUM=$(sha256sum "$DEPLOYMENT/searxng/settings.yml" | cut -d' ' -f1)
		export SEARXNG_SETTINGS_SUM
		compose up -d --no-deps searxng
	fi
	if [ -n "$browser" ]; then
		compose up -d --no-deps "$browser"
	fi
	# The logs stack is beside the brain, not part of it: an image it cannot
	# pull (busybox's, after a prune with disk-usage stopped) is warned of,
	# and the brain is still deployed.
	if [ "$grafana" = 1 ]; then
		if ! compose up -d --no-deps socket-proxy loki alloy grafana disk-usage; then
			warn "the logs stack did not start; the brain goes on"
		fi
	fi
	compose up -d --no-deps --force-recreate "${brains[@]}"
	wait_healthy

	printf '%s %s %s\n' "$slot" "$tag" "$digest" >"$STATE_DIR/current"
	# A sha- tagged image is never dangling, so -a: every image no container
	# uses, built over three days ago. until= reads the build time, not the
	# pull, so an older unused image (migrate's, a browser's, an old brain's)
	# is pulled again when next used. sandboxd's rootless Docker is not
	# reached. The deploy has succeeded, so a failed prune is only warned of.
	if ! docker image prune -af --filter until=72h >/dev/null; then
		warn "pruning old images failed; the deploy stands"
	fi
	tell "deployed $slot $digest"
}

current_slot() {
	if [ -f "$STATE_DIR/current" ]; then
		cut -d' ' -f1 "$STATE_DIR/current"
	fi
}

mkdir -p "$STATE_DIR"
# One change at a time: a merge to main and a label can land together.
exec 9>"$STATE_DIR/lock"
flock -w 900 9 || refuse "another deploy held the lock for fifteen minutes"

if [ -n "${SSH_ORIGINAL_COMMAND:-}" ]; then
	log=$STATE_DIR/deploy.log
	if [ -f "$log" ] && [ "$(wc -c <"$log")" -gt 1048576 ]; then
		mv "$log" "$log.1"
	fi
	exec >>"$log" 2>&1
	quiet=1
	say "== $(date -u +%FT%TZ) $SSH_ORIGINAL_COMMAND"
fi

case "${words[0]}" in
deploy)
	[ "${#words[@]}" -eq 4 ] || refuse "deploy takes a slot, a tag and a digest"
	slot=${words[1]} tag=${words[2]} digest=${words[3]}
	[[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || refuse "the digest is not sha256:<64 hex>"
	case "$slot" in
	main)
		[[ $tag =~ ^sha-[0-9a-f]{40}$ ]] || refuse "main deploys a sha-<commit> tag"
		printf '%s %s\n' "$tag" "$digest" >"$STATE_DIR/main"
		held=$(current_slot)
		if [ -n "$held" ] && [ "$held" != main ]; then
			tell "recorded main $digest; $held holds the slot and keeps it until it is released"
			exit 0
		fi
		switch main "$tag" "$digest"
		;;
	pr-*)
		[[ $slot =~ ^pr-[0-9]{1,7}$ ]] || refuse "a pull request slot is pr-<number>"
		[ "$tag" = "$slot" ] || refuse "a pull request deploys its own pr-<number> tag"
		switch "$slot" "$tag" "$digest"
		;;
	*) refuse "the slot is main or pr-<number>" ;;
	esac
	;;
release)
	[ "${#words[@]}" -eq 2 ] && [[ ${words[1]} =~ ^[0-9]{1,7}$ ]] || refuse "release takes a pull request number"
	slot=pr-${words[1]}
	if [ "$(current_slot)" = "$slot" ]; then
		if [ -f "$STATE_DIR/main" ]; then
			read -r main_tag main_digest <"$STATE_DIR/main"
			switch main "$main_tag" "$main_digest"
		else
			compose stop brain worker
			rm -f "$STATE_DIR/current"
			tell "stopped $slot; no main deploy is recorded to return to"
		fi
	fi
	# Pull requests deployed before the database was shared each had one of
	# their own; drop it if this one did. A no-op for every later one.
	psql_postgres "DROP DATABASE IF EXISTS openarity_pr_${words[1]} WITH (FORCE)" >/dev/null
	tell "released $slot"
	;;
status)
	if [ -f "$STATE_DIR/current" ]; then
		tell "holding the slot: $(cat "$STATE_DIR/current")"
	else
		tell "nothing deployed"
	fi
	if [ -f "$STATE_DIR/main" ]; then
		tell "newest main: $(cat "$STATE_DIR/main")"
	fi
	;;
*) refuse "unknown command ${words[0]}" ;;
esac
