#!/usr/bin/env bash
#
# One command, from a bare clone to a stack you can sign in to.
#
# Every other target here assumes the setup already happened: `make staging`
# stops on its first line without a .env, and the two OpenBao keys it needs
# are gitignored, so a clone has neither. That was fine while the only people
# running it had done the setup once by hand months ago, and wrong for
# everybody else — the README listed four targets flat, with no sign that
# three of them work from a clone and one needs an afternoon.
#
# So this generates what is missing and nothing that is already there. Run it
# twice and the second run changes nothing.
#
#   make start-docker                     # asks which identity provider and gateway
#   make start-docker PROVIDER=dex        # or does not ask
#   make start-docker GATEWAY=omniroute   # omniroute | litellm | existing | none
#   make start-docker BUILD=1             # build the brain from this tree
#
# With HTTPS_HOST, HTTPS_AUTH_HOST and CLOUDFLARE_API_TOKEN in .env, the
# dashboard and authentik are also served over HTTPS on those names; see
# docker-compose.https.yml. With CLOUDFLARE_TUNNEL_TOKEN and HOOKS_HOST, the
# webhook listener alone is reachable from the internet; see
# docker-compose.tunnel.yml.
#
set -euo pipefail

cd "$(dirname "$0")"

COMPOSE_BASE="-f docker-compose.yml"
BAO_OVERLAY="-f docker-compose.openbao.yml"
OBJECTS_OVERLAY="-f docker-compose.objects.yml"


# The dev user pinned in dex/config.yaml, as dex derives it. Committed rather
# than read back after a login, because the userID it comes from is committed
# too — see the note beside it in .env.example.
DEX_SUBJECT="CiQwZDFlOWYzYy02YTUyLTRmNWQtOGI3MS0yYzRlNmE4ZDBmMTMSBWxvY2Fs"

bold=$(tput bold 2>/dev/null || true)
dim=$(tput dim 2>/dev/null || true)
plain=$(tput sgr0 2>/dev/null || true)

say()  { printf '%s\n' "$*"; }
step() { printf '\n%s%s%s\n' "$bold" "$*" "$plain"; }
note() { printf '%s  %s%s\n' "$dim" "$*" "$plain"; }
die()  { printf '\n%s\n' "$*" >&2; exit 1; }

need() {
	command -v "$1" >/dev/null 2>&1 ||
		die "$1 is not installed, and this needs it."
}

# ------------------------------------------------------------------ the file

# A key is "set" only when it has a value. .env.example ships several of these
# empty, which is the state that has to be filled rather than left alone.
env_value() {
	[ -f .env ] || return 1
	sed -n "s/^$1=//p" .env | tail -1
}

env_is_set() {
	local value
	value=$(env_value "$1" || true)
	[ -n "$value" ]
}

# Replaces the line if the key is there, appends if it is not. The value is
# written literally, so anything containing $ must arrive already quoted —
# see the bcrypt hash below.
env_set() {
	local key=$1 value=$2
	if grep -q "^$key=" .env; then
		# A temporary file rather than sed -i: the in-place flag takes an
		# argument on BSD sed and does not on GNU, and this runs on both.
		# umask 077, because mv gives .env the temporary file's mode, and
		# under the usual 022 that is 644: every secret in it readable by
		# every user on the machine.
		(
			umask 077
			awk -v k="$key" -v v="$value" \
				'index($0, k "=") == 1 { print k "=" v; next } { print }' \
				.env > .env.tmp
		)
		mv .env.tmp .env
	else
		printf '%s=%s\n' "$key" "$value" >> .env
	fi
}

secret() { openssl rand -hex 24; }

ensure_env_file() {
	if [ ! -f .env ]; then
		cp .env.example .env
		note "wrote deployment/.env from the example"
	fi
	# Every run, not only the first: env_set used to leave the file 644, and
	# this puts back a .env it already widened.
	chmod 600 .env

	# Generated for both providers even when only one is being started, so
	# switching later is a re-run rather than another round of setup.
	#
	# Hex rather than base64: compose reads .env literally for interpolation
	# and a value is easier to reason about when it cannot contain a $, a
	# quote or an equals sign.
	local key
	for key in AUTHENTIK_SECRET_KEY AUTHENTIK_PG_PASS \
		AUTHENTIK_BOOTSTRAP_TOKEN OBJECTS_SECRET_KEY \
		LITELLM_MASTER_KEY LITELLM_PG_PASS LITELLM_UI_PASSWORD OMNIROUTE_PASSWORD \
		SEARXNG_SECRET BROWSERLESS_TOKEN; do
		env_is_set "$key" || { env_set "$key" "$(secret)"; note "generated $key"; }
	done

	env_is_set AUTHENTIK_BOOTSTRAP_PASSWORD || {
		AUTHENTIK_PASSWORD=$(secret)
		env_set AUTHENTIK_BOOTSTRAP_PASSWORD "$AUTHENTIK_PASSWORD"
		note "generated AUTHENTIK_BOOTSTRAP_PASSWORD"
	}
	env_is_set AUTHENTIK_BOOTSTRAP_EMAIL || env_set AUTHENTIK_BOOTSTRAP_EMAIL "admin@openarity.local"
	env_is_set OBJECTS_BUCKET || env_set OBJECTS_BUCKET "openarity"
	env_is_set OBJECTS_ACCESS_KEY || env_set OBJECTS_ACCESS_KEY "openarity"

	# What makes this a staging stack rather than the development one: both
	# backends refuse their in-process defaults once the environment is not
	# development, and the shared token is refused outright.
	env_set OPENARITY_ENVIRONMENT "staging"
	env_set OPENARITY_SECRETS_BACKEND "openbao"
	env_set OPENARITY_OBJECTS_BACKEND "s3"
	env_set OPENARITY_OIDC_ENABLED "true"
	env_set OPENARITY_DEV_TOKEN ""
}

# --------------------------------------------------------------- the address

# A token carries the issuer that minted it, and the brain rejects one whose
# issuer is not what it was configured with. The browser and the brain
# therefore have to reach the provider at the same address — which rules out
# loopback, because the container's is not the browser's, and
# host.docker.internal does not resolve on a macOS host.
lan_address() {
	local addr=""
	if command -v ipconfig >/dev/null 2>&1; then
		addr=$(ipconfig getifaddr en0 2>/dev/null || ipconfig getifaddr en1 2>/dev/null || true)
	fi
	if [ -z "$addr" ] && command -v hostname >/dev/null 2>&1; then
		# `|| true` for the same reason as above: -I is a Linux flag, macOS's
		# hostname rejects it, and pipefail would carry that out of the
		# substitution and end the script under set -e.
		addr=$(hostname -I 2>/dev/null | awk '{print $1}' || true)
	fi
	printf '%s' "$addr"
}

ensure_bind_addr() {
	if env_is_set BIND_ADDR; then
		BIND_ADDR=$(env_value BIND_ADDR)
	else
		BIND_ADDR=$(lan_address)
		[ -n "$BIND_ADDR" ] || die "Could not work out this machine's LAN address.
Set it by hand and run again:  echo 'BIND_ADDR=<address>' >> deployment/.env"
		env_set BIND_ADDR "$BIND_ADDR"
		note "BIND_ADDR=$BIND_ADDR — detected"
	fi

	# BIND_ADDR is an address to bind, and a wildcard is a perfectly good one:
	# 0.0.0.0 publishes on every interface. It is not an address anything can
	# *reach*, though — no issuer, no callback and no health poll may contain
	# it, and writing one into OPENARITY_OIDC_ISSUER is what put a brain into
	# a crash loop with "dial tcp 0.0.0.0:9000: connect: connection refused".
	#
	# So the two are separate from here down. BIND_ADDR is only ever handed to
	# compose; REACH_ADDR is what goes into a URL.
	case "$BIND_ADDR" in
		0.0.0.0|::|'[::]'|'*')
			REACH_ADDR=$(lan_address)
			[ -n "$REACH_ADDR" ] || REACH_ADDR=127.0.0.1
			note "BIND_ADDR=$BIND_ADDR publishes everywhere; addressing it as $REACH_ADDR"
			;;
		*)
			REACH_ADDR=$BIND_ADDR
			;;
	esac

	# Resolved once, here, because env_value succeeds with empty output when
	# the key is absent — so `$(env_value API_PORT || echo 21120)` never took
	# the fallback and wrote a redirect URI with no port in it at all:
	# http://192.168.1.11:/ui/callback. ${x:-default} tests the value; `||`
	# only tests the exit status.
	API_PORT=$(env_value API_PORT || true)
	API_PORT=${API_PORT:-21120}
	say ""
	say "  The identity provider and Postgres are reachable from your network"
	say "  while the stack is up. That is the trade for a browser login that"
	say "  works; on an untrusted network, stop here and read README.md."
}

# ------------------------------------------------------------------- openbao

# The compose command is a parameter because the file set is not constant.
# Compose interpolates every `:?` guard in every file it was handed *before*
# it looks at which service the command names — so while DEX_PASSWORD_HASH is
# still empty, any call carrying the dex overlay fails, whatever service it
# was about. The OpenBao phase therefore talks to compose through $BAO_COMPOSE,
# which carries the base file and the OpenBao overlay and nothing else.
wait_healthy() {
	local service=$1 compose=${2:-$COMPOSE} id deadline
	deadline=$(( $(date +%s) + 120 ))
	while :; do
		id=$($compose ps -q "$service" 2>/dev/null || true)
		if [ -n "$id" ] &&
			[ "$(docker inspect -f '{{.State.Health.Status}}' "$id" 2>/dev/null)" = "healthy" ]; then
			return 0
		fi
		[ "$(date +%s)" -lt "$deadline" ] ||
			die "$service did not become healthy within two minutes.
Look at it with:  docker compose $COMPOSE_FILES logs $service"
		sleep 2
	done
}

# An OpenBao that has never been initialised answers 501 on /v1/sys/health,
# and the overlay's healthcheck is a wget that fails on any non-2xx — so it is
# *never* healthy until `bao init` has run. Waiting for health before
# initialising therefore waits forever, on exactly the machine this target
# exists for: one that has never run this before. `bao status` answers as soon
# as the server is listening, whatever state it is in, so that is what says it
# is ready to be initialised.
wait_bao_answering() {
	local deadline said
	deadline=$(( $(date +%s) + 120 ))
	while :; do
		# Captured and then matched, rather than piped into grep. `bao status`
		# exits 2 whenever the store is sealed — which a fresh one always is —
		# and this script runs with pipefail, so the pipeline would carry that
		# 2 out even though grep matched. The test never passed and the wait
		# ran to its deadline while the answer was on stdout the whole time.
		said=$($BAO_COMPOSE exec -T -e BAO_ADDR=http://127.0.0.1:8200 openbao \
			bao status 2>/dev/null || true)
		case "$said" in
			*Initialized*) return 0 ;;
		esac
		[ "$(date +%s)" -lt "$deadline" ] ||
			die "OpenBao did not start within two minutes.
Look at it with:  docker logs --tail 30 openarity-openbao-1"
		sleep 2
	done
}

# OpenBao runs as its own user inside the container, uid 100, and reads the
# unseal key through a bind mount. Docker Desktop hides ownership on a bind
# mount, so a key only this user can read works on a Mac. A Linux host shows
# the container the real owner and mode, and OpenBao, unable to read its
# key, never unseals: "did not start within two minutes", on a fresh Ubuntu
# server, with nothing in the message about permissions.
#
# The key stays this user's. Its group may read it, and the overlay adds the
# container to that group by number (OPENBAO_KEY_GID). That is only private
# if the group is: Ubuntu gives every user a group of their own, but a
# shared primary group — macOS's staff, or a site's users — would hand the
# key to everyone in it, so this checks rather than assumes, and refuses.
# Giving the key to uid 100 instead would give it to whichever account the
# host has there. Run every time, so a key made before this is fixed too.
key_readable_by_openbao() {
	[ "$(uname -s)" = Linux ] || return 0

	local gid user group sharing
	gid=$(id -g)
	user=$(id -un)
	group=$(getent group "$gid") || die "Could not look up group $gid."
	sharing=$(getent passwd | awk -F: -v g="$gid" -v me="$user" '$4 == g && $1 != me' | wc -l)
	if [ "${group%%:*}" != "$user" ] || [ -n "$(printf '%s' "$group" | cut -d: -f4)" ] || [ "$sharing" -ne 0 ]; then
		die "OpenBao reads its unseal key through your primary group, ${group%%:*}, and it is not yours alone.
Run this as a user with a group of its own, as useradd gives by default."
	fi

	chmod 750 openbao/keys
	chmod 640 openbao/keys/unseal.key
	env_set OPENBAO_KEY_GID "$gid"
}

ensure_openbao() {
	mkdir -p openbao/keys

	if [ ! -f openbao/keys/unseal.key ]; then
		# Exactly 32 bytes: the static seal takes an AES-256 key and rejects
		# any other length.
		openssl rand -out openbao/keys/unseal.key 32
		chmod 600 openbao/keys/unseal.key
		note "generated openbao/keys/unseal.key"
	fi
	key_readable_by_openbao

	make bao-up >/dev/null
	wait_bao_answering

	if [ ! -f openbao/keys/init-keys.json ]; then
		make bao-init >/dev/null
		note "initialised OpenBao — recovery keys in openbao/keys/init-keys.json"
	fi

	# Only now can it be: an initialised, self-unsealing store answers 200.
	wait_healthy openbao "$BAO_COMPOSE"

	# Always, rather than only when the AppRole lines are empty. A secret_id
	# is a credential with a lease; minting a fresh one costs a round trip and
	# means a stack whose store was rebuilt still starts. The role and policy
	# are written idempotently, so nothing accumulates.
	local minted
	minted=$(make bao-approle 2>/dev/null | grep '^OPENARITY_SECRETS_APPROLE_')
	[ -n "$minted" ] || die "Could not mint the brain's AppRole. Try: make bao-approle"

	env_set OPENARITY_SECRETS_APPROLE_ID "$(printf '%s' "$minted" |
		sed -n 's/^OPENARITY_SECRETS_APPROLE_ID=//p')"
	env_set OPENARITY_SECRETS_APPROLE_SECRET "$(printf '%s' "$minted" |
		sed -n 's/^OPENARITY_SECRETS_APPROLE_SECRET=//p')"
	note "minted the brain's AppRole"
}

# ----------------------------------------------------------------------- dex

ensure_dex() {
	if ! env_is_set DEX_PASSWORD_HASH; then
		DEX_PASSPHRASE=$(openssl rand -base64 15 | tr -d '/+=' | cut -c1-16)

		local hash
		hash=$(docker run --rm httpd:2.4-alpine \
			htpasswd -nbBC 10 '' "$DEX_PASSPHRASE" 2>/dev/null | cut -d: -f2 | tr -d '\r\n')
		[ -n "$hash" ] || die "Could not hash the passphrase. Is Docker running?"

		# Single-quoted, and that is not tidiness: a bcrypt hash contains $,
		# and compose reads an unquoted one as a variable reference — $2y$10$abc
		# becomes y0abc, and dex then refuses every password silently.
		env_set DEX_PASSWORD_HASH "'$hash'"

		# Printed here, not in the summary at the end. By this line the hash
		# is written and the passphrase exists nowhere else, so any later step
		# that fails — and several can, they start containers — would take it
		# with it. Both earlier runs of this script did exactly that.
		say ""
		say "  sign in as   dev@openarity.local"
		say "  passphrase   ${bold}$DEX_PASSPHRASE${plain}"
		say ""
		say "  Write it down. Only its hash is kept, in deployment/.env."
	fi

	env_set OPENARITY_OIDC_ISSUER "http://$REACH_ADDR:5556"
	env_set OPENARITY_OIDC_AUDIENCE "openarity"
	env_set OPENARITY_SUPER_ADMINS "$DEX_SUBJECT"
}

# ----------------------------------------------------------------- authentik

# Everything dex has in a committed file, authentik keeps in a database and
# creates over an API — so this is the long half, and the brittle one. The
# out-of-box setup flow already 404s in current versions, which is why the
# admin is bootstrapped from the environment instead.
ensure_authentik() {
	$COMPOSE up -d authentik-postgresql authentik-server authentik-worker >/dev/null
	wait_healthy authentik-server

	local token
	token=$(env_value AUTHENTIK_BOOTSTRAP_TOKEN)

	local client_id
	client_id=$(AUTHENTIK_URL="http://$REACH_ADDR:9000" AUTHENTIK_TOKEN="$token" \
		DASHBOARD_ORIGIN="$DASHBOARD_URL" \
		LOOPBACK_ORIGINS="http://localhost:$API_PORT,http://127.0.0.1:$API_PORT" \
		python3 authentik-provision.py) ||
		die "Could not provision authentik. Its log may say why:
  docker compose $COMPOSE_FILES logs authentik-server"

	[ -z "$HTTPS_HOST" ] || ensure_https

	env_set OPENARITY_OIDC_ISSUER "$AUTH_URL/application/o/openarity/"
	env_set OPENARITY_OIDC_AUDIENCE "$client_id"
	env_set OPENARITY_SUPER_ADMINS "akadmin"
	note "authentik provider ready"
}

# ------------------------------------------------------------------- gateway

wait_answering() {
	local url=$1 deadline code
	deadline=$(( $(date +%s) + 180 ))
	while :; do
		code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 "$url" 2>/dev/null || true)
		case "$code" in
			000) ;;
			*) return 0 ;;
		esac
		[ "$(date +%s)" -lt "$deadline" ] ||
			die "The gateway did not answer $url within three minutes.
It will say why:  docker compose $COMPOSE_FILES logs $GATEWAY"
		sleep 2
	done
}

ensure_litellm() {
	LITELLM_PORT=$(env_value LITELLM_PORT || true)
	LITELLM_PORT=${LITELLM_PORT:-14000}

	$COMPOSE up -d litellm-postgresql litellm >/dev/null
	wait_answering "http://$REACH_ADDR:$LITELLM_PORT/health/liveliness"

	GATEWAY_URL="http://$REACH_ADDR:$LITELLM_PORT/v1"
	GATEWAY_DASHBOARD="http://$REACH_ADDR:$LITELLM_PORT/ui"

	# .env is what compose hands the brain, and the brain is a container: it
	# reaches the gateway by service name, on the port it listens on inside
	# the network. GATEWAY_URL above is the same gateway from this machine,
	# where REACH_ADDR may be 127.0.0.1 — which in a container is itself.
	env_set OPENARITY_LLM_BASE_URL "http://litellm:4000/v1"

	# Never the master key. It is LiteLLM's root credential: it mints keys,
	# edits models and reads every team's spend, and .env is what compose
	# hands the brain, the worker and the migrate step. They are given a
	# virtual key, minted in the console and limited to calling models, or no
	# key at all. This script wrote the master key here for one commit; if it
	# is still there, take it back out.
	local master
	master=$(env_value LITELLM_MASTER_KEY || true)
	if [ -n "$master" ] && [ "$(env_value OPENARITY_LLM_API_KEY || true)" = "$master" ]; then
		env_set OPENARITY_LLM_API_KEY ""
		note "OPENARITY_LLM_API_KEY held LiteLLM's master key, and has been emptied"
	fi
	GATEWAY_KEY=$(env_value OPENARITY_LLM_API_KEY || true)
	note "LiteLLM answering on $LITELLM_PORT"
}

ensure_omniroute() {
	local addr
	OMNIROUTE_PORT=$(env_value OMNIROUTE_PORT || true)
	OMNIROUTE_PORT=${OMNIROUTE_PORT:-20128}
	# Asked where it is published: OMNIROUTE_BIND can move it off BIND_ADDR,
	# and waiting at REACH_ADDR then waits out the deadline on a closed port.
	addr=$(env_value OMNIROUTE_BIND || true)
	case "$addr" in
		"" | 0.0.0.0) addr=$REACH_ADDR ;;
	esac

	$COMPOSE up -d omniroute >/dev/null
	wait_answering "http://$addr:$OMNIROUTE_PORT/v1/models"

	GATEWAY_URL="http://$addr:$OMNIROUTE_PORT/v1"
	GATEWAY_KEY=$(env_value OMNIROUTE_API_KEY || true)
	GATEWAY_DASHBOARD="http://$addr:$OMNIROUTE_PORT/dashboard"

	# The in-network address, for the reason given in ensure_litellm.
	env_set OPENARITY_LLM_BASE_URL "http://omniroute:20128/v1"
	[ -n "$GATEWAY_KEY" ] && env_set OPENARITY_LLM_API_KEY "$GATEWAY_KEY"
	note "OmniRoute answering on $OMNIROUTE_PORT"
}

ensure_existing() {
	GATEWAY_URL=${LLM_BASE_URL:-}
	GATEWAY_KEY=${LLM_API_KEY:-}
	GATEWAY_DASHBOARD=""

	if [ -z "$GATEWAY_URL" ]; then
		[ -t 0 ] || die "GATEWAY=existing needs LLM_BASE_URL, and there is no terminal to ask at.
  LLM_BASE_URL=http://host:port/v1 LLM_API_KEY=… make start-docker GATEWAY=existing"
		printf '  base URL (ending in /v1): '
		read -r GATEWAY_URL
	fi
	[ -n "$GATEWAY_URL" ] || die "No base URL given."
	case "$GATEWAY_URL" in
		*://localhost*|*://127.*)
			note "the brain runs in a container, where $GATEWAY_URL is the container itself —"
			note "use an address it can reach, such as host.docker.internal or this machine's" ;;
	esac

	if [ -z "$GATEWAY_KEY" ] && [ -t 0 ]; then
		printf '  API key (blank if it needs none): '
		read -r GATEWAY_KEY
	fi

	env_set OPENARITY_LLM_BASE_URL "$GATEWAY_URL"
	env_set OPENARITY_LLM_API_KEY "$GATEWAY_KEY"

	local code
	code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 \
		-H "Authorization: Bearer $GATEWAY_KEY" "$GATEWAY_URL/models" 2>/dev/null || true)
	case "$code" in
		000) note "nothing answered $GATEWAY_URL/models — recorded anyway" ;;
		200) note "$GATEWAY_URL answered and accepted the key" ;;
		*)   note "$GATEWAY_URL answered $code — recorded, but check the key" ;;
	esac
}

# --------------------------------------------------------------------- https

# The addresses a browser uses. Plain HTTP at REACH_ADDR unless .env names
# HTTPS hosts, and then only those: a page at a LAN or tailnet address over
# plain HTTP cannot sign in at all, because Web Crypto exists only in a secure
# context, so registering it would offer a login that always fails.
public_urls() {
	if [ -n "$HTTPS_HOST" ]; then
		DASHBOARD_URL="https://$HTTPS_HOST"
		AUTH_URL="https://$HTTPS_AUTH_HOST"
	else
		DASHBOARD_URL="http://$REACH_ADDR:$API_PORT"
		AUTH_URL="http://$REACH_ADDR:9000"
	fi
}

# The first line of the apps host's site file, which marks it as this
# script's to rewrite and remove.
APPS_SITE_MARK="# Written by start-docker.sh from HTTPS_APPS_HOST in .env; rewritten and removed with it."

# Where the apps host's site sends its requests: the brain's API listener,
# which tells the apps host from the dashboard's by name.
APPS_UPSTREAM="brain:21120"

# The apps host's site block for the name $1, as this script writes it
# below its mark.
apps_site_block() {
	printf '%s {\n\treverse_proxy %s\n}\n' "$1" "$APPS_UPSTREAM"
}

# Whether caddy/sites/apps.caddy carries this script's mark.
apps_site_marked() {
	[ "$(head -n 1 caddy/sites/apps.caddy)" = "$APPS_SITE_MARK" ]
}

# Whether caddy/sites/apps.caddy is, byte for byte, the block a first
# version of this script wrote unmarked, for the name it wrote into
# OPENARITY_APPS_ORIGIN beside it.
apps_site_unmarked_ours() {
	local written
	written=$(env_value OPENARITY_APPS_ORIGIN || true)
	written=${written#https://}
	[ -n "$written" ] && apps_site_block "$written" | cmp -s - caddy/sites/apps.caddy
}

# MCP Apps' pages are framed from a name of their own, which the brain
# answers with the apps' proxy alone. Optional: without it no app is drawn,
# and a tool's words stand in. The site file is this script's, marked as
# such, so taking the name out of .env takes the host and the setting away;
# a site file someone wrote by hand under the same name is never touched.
# Reads HTTPS_HOST and HTTPS_AUTH_HOST, and sets HTTPS_APPS_HOST for
# ensure_https. deployment/start-docker_test.sh runs it on its own.
set_apps_host() {
	local label other
	HTTPS_APPS_HOST=$(env_value HTTPS_APPS_HOST || true)
	if [ -n "$HTTPS_APPS_HOST" ] && [ -z "$HTTPS_HOST" ]; then
		note "HTTPS_APPS_HOST is set without HTTPS_HOST, so apps stay off: the apps host is served beside the dashboard's."
		HTTPS_APPS_HOST=""
	fi
	if [ -n "$HTTPS_APPS_HOST" ]; then
		HTTPS_APPS_HOST=$(printf '%s' "$HTTPS_APPS_HOST" | tr '[:upper:]' '[:lower:]')
		# The brain holds a declared domain to the same rule (internal/api/appsproxy/csp.go).
		label='[a-z0-9]([a-z0-9-]*[a-z0-9])?'
		[[ "$HTTPS_APPS_HOST" =~ ^($label\.)+$label$ && "${HTTPS_APPS_HOST##*.}" =~ [a-z] ]] ||
			die "HTTPS_APPS_HOST is '$HTTPS_APPS_HOST', which is not a host name. Write one alone, such as apps.example.com."
		for other in "$HTTPS_HOST" "$HTTPS_AUTH_HOST"; do
			[ "$HTTPS_APPS_HOST" != "$(printf '%s' "$other" | tr '[:upper:]' '[:lower:]')" ] ||
				die "HTTPS_APPS_HOST is $HTTPS_APPS_HOST, which another name in .env already has. Apps need a name of their own."
		done
		# An unmarked file is adopted only here, when the name is asked for: one
		# left without it may be the operator's own, and is never deleted.
		[ ! -f caddy/sites/apps.caddy ] || apps_site_marked || apps_site_unmarked_ours ||
			die "caddy/sites/apps.caddy was not written by this script. Move it aside, or take HTTPS_APPS_HOST out of .env."
		mkdir -p caddy/sites
		{ printf '%s\n' "$APPS_SITE_MARK"; apps_site_block "$HTTPS_APPS_HOST"; } > caddy/sites/apps.caddy
		env_set OPENARITY_APPS_ORIGIN "https://$HTTPS_APPS_HOST"
	elif [ -f caddy/sites/apps.caddy ] && apps_site_marked; then
		rm -f caddy/sites/apps.caddy
		env_set OPENARITY_APPS_ORIGIN ""
	elif [ -f caddy/sites/apps.caddy ] && env_is_set OPENARITY_APPS_ORIGIN; then
		note "caddy/sites/apps.caddy has no mark of this script's, so it is left, and OPENARITY_APPS_ORIGIN with it.
Delete both to turn apps off, or set HTTPS_APPS_HOST to have this script keep them."
	elif [ -n "$HTTPS_HOST" ] && [ ! -f caddy/sites/apps.caddy ] && env_is_set OPENARITY_APPS_ORIGIN; then
		# Left as it is: the name may be served from a site file or a tunnel of
		# the operator's own. If nothing serves it, apps draw nothing.
		note "OPENARITY_APPS_ORIGIN is set and no site file here serves it. If nothing else does, take it out of .env, or set HTTPS_APPS_HOST."
	fi
}

# Caddy, and a certificate for both names, before the issuer points at them.
# The brain reads the issuer's discovery document when it starts and will not
# start without it, so a brain started first would crash-loop until Let's
# Encrypt answered.
#
# The issuer authentik reports is compared, not only whether it answers.
# authentik builds it from the request, so if it did not believe the
# forwarded scheme it would say http://, every token would carry that, and
# the brain would reject them all with a message about issuers.
ensure_https() {
	# Made here, as this user: a bind mount of a missing folder has Docker
	# make it, owned by root, and no site file could then be written into it.
	mkdir -p caddy/sites
	local running
	running=$($COMPOSE ps --status running -q caddy 2>/dev/null || true)
	$COMPOSE up -d --build caddy >/dev/null
	# A Caddy already running read its site files when it started, and up
	# leaves it running when nothing in compose changed: a site file added
	# or removed since is only seen on a reload. One just started has read
	# them all, and may not be listening for a reload yet.
	if [ -n "$running" ]; then
		$COMPOSE exec -T caddy caddy reload --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1 ||
			note "Caddy did not reload; a site file added since it started is not served until it restarts."
	fi

	local want="$AUTH_URL/application/o/openarity/" got deadline
	local url="${want}.well-known/openid-configuration"
	deadline=$(( $(date +%s) + 300 ))
	while :; do
		got=$(curl -fsS --max-time 5 "$url" 2>/dev/null |
			python3 -c 'import json, sys; print(json.load(sys.stdin)["issuer"])' 2>/dev/null || true)
		[ "$got" = "$want" ] && break
		[ -z "$got" ] || die "authentik answers at $AUTH_URL, but calls itself $got rather than $want.
It did not trust the X-Forwarded-Proto Caddy sent; its log says from where:
  docker compose $COMPOSE_FILES logs authentik-server"
		[ "$(date +%s)" -lt "$deadline" ] || die "Nothing answered $url with a valid certificate within five minutes.
Caddy's log says why. Usually the token's permissions, or an A record that is
proxied (orange cloud) or does not point at $REACH_ADDR:
  docker compose $COMPOSE_FILES logs caddy"
		sleep 5
	done
	note "$HTTPS_HOST and $HTTPS_AUTH_HOST answer over HTTPS"

	# The apps host answers once its certificate is in, whatever the brain
	# behind it says yet: any answer over TLS is enough. Apps are optional,
	# so a name that never answers turns them off rather than the stack.
	[ -n "$HTTPS_APPS_HOST" ] || return 0
	deadline=$(( $(date +%s) + 300 ))
	until curl -sS -o /dev/null --max-time 5 "https://$HTTPS_APPS_HOST/" 2>/dev/null; do
		if [ "$(date +%s)" -ge "$deadline" ]; then
			note "https://$HTTPS_APPS_HOST did not answer with a valid certificate within five minutes, so apps are turned off.
Usually its A record is missing, proxied (orange cloud) or not pointing at $REACH_ADDR:
  docker compose $COMPOSE_FILES logs caddy"
			env_set OPENARITY_APPS_ORIGIN ""
			HTTPS_APPS_HOST=""
			return 0
		fi
		sleep 5
	done
	note "$HTTPS_APPS_HOST has its certificate; the brain answers it with the apps' proxy once it is up"
}

# The tunnel is configured in Cloudflare, not here, so this can only ask the
# public name and say what came back. Not fatal: the stack is up either way,
# and the usual cause is a public hostname not yet pointed at brain:21121.
check_tunnel() {
	local url="https://$HOOKS_HOST/healthz" code="" deadline
	deadline=$(( $(date +%s) + 90 ))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "$url" 2>/dev/null || true)
		[ "$code" = 200 ] && break
		sleep 3
	done
	if [ "$code" = 200 ]; then
		note "$HOOKS_HOST reaches the webhook listener"
	else
		note "$url answered ${code:-nothing}, not 200. In Cloudflare, the tunnel's public hostname
  should be $HOOKS_HOST → HTTP brain:21121. cloudflared's log:
  docker compose $COMPOSE_FILES logs cloudflared"
	fi
}

# --------------------------------------------------------------------- start

# At $BIND_ADDR, not loopback. BIND_ADDR moves every published port, so on a
# machine where it is the LAN address nothing is listening on 127.0.0.1 at all
# — polling there waits out the deadline while the stack is up and answering.
# It is also the only address the browser may use: dex's redirect URI is
# DASHBOARD_ORIGIN/ui/callback, built from this same value, so a sign-in
# started at loopback fails at the callback.
wait_ready() {
	local url="http://$REACH_ADDR:$API_PORT/readyz" deadline
	deadline=$(( $(date +%s) + 180 ))
	while :; do
		if [ "$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 "$url" 2>/dev/null)" = "200" ]; then
			return 0
		fi
		[ "$(date +%s)" -lt "$deadline" ] || die "The brain did not answer $url within three minutes.
It will say why:  docker compose $COMPOSE_FILES logs brain"
		sleep 2
	done
}

# ---------------------------------------------------------------------- main

need docker
need openssl
need python3
need curl
docker info >/dev/null 2>&1 || die "Docker is not running."

PROVIDER=${PROVIDER:-}
if [ -z "$PROVIDER" ]; then
	if [ -t 0 ]; then
		say ""
		say "${bold}Which identity provider?${plain}"
		say "  1) dex        one container, configuration committed to this repo"
		say "  2) authentik  three containers, an admin UI, federates Google and the rest"
		say ""
		printf '  [1] '
		read -r answer
		case "${answer:-1}" in
			1|dex) PROVIDER=dex ;;
			2|authentik) PROVIDER=authentik ;;
			*) die "Answer 1 or 2." ;;
		esac
	else
		PROVIDER=dex
		note "not a terminal — taking dex, the default"
	fi
fi

case "$PROVIDER" in
	dex)       PROVIDER_OVERLAY="-f docker-compose.dex.yml" ;;
	authentik) PROVIDER_OVERLAY="-f docker-compose.authentik.yml" ;;
	*) die "PROVIDER must be dex or authentik, not $PROVIDER." ;;
esac

GATEWAY=${GATEWAY:-}
if [ -z "$GATEWAY" ]; then
	if [ -t 0 ]; then
		say ""
		say "${bold}Which model gateway?${plain}"
		say "  1) none       nothing in the brain calls one yet"
		say "  2) omniroute  a dashboard for providers and routing, 4.1GB image, port 20128"
		say "  3) litellm    1.2GB and its own Postgres, port 14000"
		say "  4) existing   an OpenAI-compatible endpoint you already run"
		say ""
		printf '  [1] '
		read -r answer
		case "${answer:-1}" in
			1|none) GATEWAY=none ;;
			2|omniroute) GATEWAY=omniroute ;;
			3|litellm) GATEWAY=litellm ;;
			4|existing) GATEWAY=existing ;;
			*) die "Answer 1, 2, 3 or 4." ;;
		esac
	else
		GATEWAY=none
		note "not a terminal — starting no gateway"
	fi
fi

case "$GATEWAY" in
	none)      GATEWAY_OVERLAY="" ;;
	existing)  GATEWAY_OVERLAY="" ;;
	omniroute) GATEWAY_OVERLAY="-f docker-compose.omniroute.yml" ;;
	litellm)   GATEWAY_OVERLAY="-f docker-compose.litellm.yml" ;;
	*) die "GATEWAY must be none, omniroute, litellm or existing, not $GATEWAY." ;;
esac

# The published image unless asked otherwise. A clone that wants its own tree
# built passes BUILD=1 and waits for the compile instead of the pull.
if [ -n "${BUILD:-}" ]; then
	IMAGE_OVERLAY=""
	BUILD_FLAG="--build"
else
	IMAGE_OVERLAY="-f docker-compose.image.yml"
	BUILD_FLAG=""
fi

# Read before the file set is built, because the overlay is part of it.
HTTPS_HOST=$(env_value HTTPS_HOST || true)
HTTPS_AUTH_HOST=""
HTTPS_OVERLAY=""
if [ -n "$HTTPS_HOST" ]; then
	[ "$PROVIDER" = authentik ] || die "HTTPS_HOST is set, and HTTPS is wired for authentik only.
Run with PROVIDER=authentik, or take HTTPS_HOST out of deployment/.env."
	HTTPS_AUTH_HOST=$(env_value HTTPS_AUTH_HOST || true)
	[ -n "$HTTPS_AUTH_HOST" ] || die "HTTPS_HOST is set without HTTPS_AUTH_HOST, the name authentik is served on."
	env_is_set CLOUDFLARE_API_TOKEN || die "HTTPS_HOST is set without CLOUDFLARE_API_TOKEN, which the certificate is proven with."
	HTTPS_OVERLAY="-f docker-compose.https.yml"
	# Into .env, as the webhook URL is, so staging/deploy.sh keeps it: where
	# an MCP server's sign-in sends the browser back, the dashboard's origin.
	env_set OPENARITY_PUBLIC_URL "https://$HTTPS_HOST"
fi

set_apps_host

HOOKS_HOST=""
TUNNEL_OVERLAY=""
if env_is_set CLOUDFLARE_TUNNEL_TOKEN; then
	HOOKS_HOST=$(env_value HOOKS_HOST || true)
	[ -n "$HOOKS_HOST" ] || die "CLOUDFLARE_TUNNEL_TOKEN is set without HOOKS_HOST, the public name the tunnel serves."
	TUNNEL_OVERLAY="-f docker-compose.tunnel.yml"
	# Into .env rather than the overlay, so staging/deploy.sh, which recreates
	# the brain without this overlay, still hands every channel its full URL.
	# Every run: the tunnel decides the public name, so a changed HOOKS_HOST
	# must not leave the old one behind.
	env_set OPENARITY_WEBHOOK_PUBLIC_URL "https://$HOOKS_HOST"
fi

COMPOSE_FILES="$COMPOSE_BASE $PROVIDER_OVERLAY $GATEWAY_OVERLAY $IMAGE_OVERLAY $BAO_OVERLAY $OBJECTS_OVERLAY $HTTPS_OVERLAY $TUNNEL_OVERLAY"
COMPOSE="docker compose $COMPOSE_FILES"
# The same `env` prefix the Makefile's $(BOOTSTRAP) carries, and for the same
# reason: the OpenBao overlay guards both halves of the AppRole with `:?`, and
# compose interpolates every guard in every file it was handed before it looks
# at which service the command names. On a fresh clone those two are empty
# until this phase mints them — so without this, every call here failed on
# interpolation rather than on OpenBao, with the reason sent to the /dev/null
# the callers redirect stderr to. wait_bao_answering then waited out its full
# deadline while `bao status` was answering the whole time.
BAO_COMPOSE="env OPENARITY_SECRETS_APPROLE_ID=bootstrap OPENARITY_SECRETS_APPROLE_SECRET=bootstrap docker compose $COMPOSE_BASE $BAO_OVERLAY"

step "Settings"
ensure_env_file
ensure_bind_addr
public_urls

step "Secret store"
ensure_openbao

step "Identity provider — $PROVIDER"
case "$PROVIDER" in
	dex)       ensure_dex ;;
	authentik) ensure_authentik ;;
esac

GATEWAY_URL=""
GATEWAY_KEY=""
GATEWAY_DASHBOARD=""
if [ "$GATEWAY" != none ]; then
	step "Model gateway — $GATEWAY"
	case "$GATEWAY" in
		omniroute) ensure_omniroute ;;
		litellm)   ensure_litellm ;;
		existing)  ensure_existing ;;
	esac
fi

step "Starting"
# shellcheck disable=SC2086 # every one of these is a flag we wrote
$COMPOSE --profile brain up -d $BUILD_FLAG
wait_ready
if [ -n "$HTTPS_HOST" ] &&
	[ "$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "$DASHBOARD_URL/readyz")" != 200 ]; then
	note "the brain is up, but $DASHBOARD_URL/readyz did not answer 200 — see: docker compose $COMPOSE_FILES logs caddy"
fi
[ -z "$HOOKS_HOST" ] || check_tunnel

say ""
say "${bold}Openarity is running.${plain}"
say ""
say "  dashboard    $DASHBOARD_URL/ui"
[ -z "$HOOKS_HOST" ] || say "  webhooks     https://$HOOKS_HOST/hooks/<provider>/<channel id>"
if [ "$PROVIDER" = dex ]; then
	say "  sign in as   dev@openarity.local"
	if [ -n "${DEX_PASSPHRASE:-}" ]; then
		say "  passphrase   $DEX_PASSPHRASE"
		say ""
		say "Write it down. Only its hash is kept, in deployment/.env."
	else
		say "  passphrase   the one from the first run — deployment/.env has only its hash"
	fi
else
	say "  authentik    $AUTH_URL"
	say "  sign in as   akadmin"
	say "  passphrase   ${AUTHENTIK_PASSWORD:-AUTHENTIK_BOOTSTRAP_PASSWORD in deployment/.env}"
fi

if [ -n "$GATEWAY_URL" ]; then
	say ""
	say "  gateway      $GATEWAY_URL"
	[ -n "$GATEWAY_DASHBOARD" ] && say "  its console  $GATEWAY_DASHBOARD"
	case "$GATEWAY" in
		omniroute)
			say ""
			say "  It routes nothing until you add a provider and mint a key in"
			say "  that console, then put the key in deployment/.env as"
			say "  OMNIROUTE_API_KEY and run this again."
			;;
		litellm)
			say ""
			say "  It routes nothing until a provider key is in deployment/.env"
			say "  — ANTHROPIC_API_KEY or OPENAI_API_KEY — and litellm restarts."
			if [ -z "$GATEWAY_KEY" ]; then
				say ""
				say "  The brain has no key for it yet. Mint a virtual key in that"
				say "  console and put it in deployment/.env as OPENARITY_LLM_API_KEY."
				say "  Not LITELLM_MASTER_KEY: that one administers the gateway."
			fi
			;;
	esac
	say ""
	say "  The brain is given it through deployment/.env. To run the SDK's"
	say "  examples against it from this machine:"
	say ""
	say "${dim}  export OPENARITY_LLM_BASE_URL=$GATEWAY_URL${plain}"
	say "${dim}  export OPENARITY_LLM_API_KEY=…   # in deployment/.env${plain}"
fi

say ""
say "${dim}  oa context create local --server $DASHBOARD_URL${plain}"
say "${dim}  oa login${plain}"
say ""
