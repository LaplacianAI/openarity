#!/usr/bin/env bash
# The cases start-docker.sh's apps host must get right, each in a scratch
# folder with its own .env: the name checked, the site file written and
# marked, a marked one rewritten and removed, an unmarked one adopted only
# when HTTPS_APPS_HOST asks for it and never deleted, a hand-set origin left.
# The functions are taken from the script itself, so these run what it runs.
set -euo pipefail

script="$(cd "$(dirname "$0")" && pwd)/start-docker.sh"
failed=0
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT

# The script's own definitions it is tested with: its messages, .env
# helpers and apps host. A function is that one line when it closes there
# (a comment after it allowed), or else runs from its "name() {" line to the
# first "}" at the start of a line, and must hold no other function; one
# written otherwise is not found, and the test says so rather than run
# whatever followed it.
fns=(note die env_value env_is_set env_set apps_site_block apps_site_marked apps_site_unmarked_ours set_apps_host)
vars=(APPS_SITE_MARK APPS_UPSTREAM)
definitions="$root/definitions.sh"
{
	# note's colours, which the script reads from the terminal.
	echo 'bold="" dim="" plain=""'
	for var in "${vars[@]}"; do
		line=$(grep -E "^$var=" "$script") || { echo "FAIL start-docker.sh sets no $var" >&2; exit 1; }
		printf '%s\n' "$line"
	done
	for fn in "${fns[@]}"; do
		body=$(grep -E "^$fn\(\) *\{.*\} *(#.*)?\$" "$script" || sed -n "/^$fn() {/,/^}/p" "$script")
		[ -n "$body" ] || { echo "FAIL start-docker.sh has no $fn, or not written as the test reads it" >&2; exit 1; }
		[ "$(grep -cE '^[a-z_]+\(\) *\{' <<<"$body")" = 1 ] ||
			{ echo "FAIL $fn, as the test reads it, runs into another function" >&2; exit 1; }
		printf '%s\n' "$body"
	done
} > "$definitions"
. "$definitions"
for fn in "${fns[@]}"; do
	declare -F "$fn" >/dev/null || { echo "FAIL $fn did not load" >&2; exit 1; }
done
for var in "${vars[@]}"; do
	[ -n "${!var}" ] || { echo "FAIL $var is empty" >&2; exit 1; }
done

nl=$'\n'
legacy="apps.example.com {${nl}	reverse_proxy brain:21120${nl}}"
hand="apps.example.com {${nl}	reverse_proxy elsewhere:1${nl}}"

# case NAME — a scratch folder with .env holding the remaining arguments
# (KEY=value lines), entered for the case's checks.
dir=""
case_() {
	name=$1 case_failed=0
	shift
	dir=$(mktemp -d "$root/case.XXXXXX")
	mkdir -p "$dir/caddy/sites"
	printf '%s\n' "$@" > "$dir/.env"
}

# run HTTPS_HOST — set_apps_host with the dashboard at that name, in a bash
# of its own under the script's set -euo pipefail, so a command that would
# stop the script stops it here too; its exit status in status, what it
# said in said, and HTTPS_APPS_HOST as it left it.
run() {
	status=0
	said=$(cd "$dir" && bash -c 'set -euo pipefail
		. "$1"
		HTTPS_HOST=$2 HTTPS_AUTH_HOST=auth.example.com
		set_apps_host
		printf "\nAPPS=%s" "$HTTPS_APPS_HOST"' run "$definitions" "$1" 2>&1) || status=$?
}

site() { [ -f "$dir/caddy/sites/apps.caddy" ] && cat "$dir/caddy/sites/apps.caddy"; }
origin() { (cd "$dir" && env_value OPENARITY_APPS_ORIGIN || true); }

check() {
	if eval "$1"; then :; else
		echo "FAIL $name: $1 (status $status, said: $said)" >&2
		failed=1 case_failed=1
	fi
}
done_() { [ "$case_failed" = 1 ] || echo "ok   $name"; rm -rf "$dir"; }

case_ "a name is written into a marked site file and the origin" HTTPS_APPS_HOST=Apps.Example.com
run dash.example.com
check '[ $status = 0 ]'
check '[ "$(site)" = "$APPS_SITE_MARK$nl$legacy" ]'
check '[ "$(origin)" = https://apps.example.com ]'
check '[[ $said == *APPS=apps.example.com ]]'
done_

for bad in a..b.example.com a.-b.example.com -apps.example.com 1.2.3.4 localhost apps.example.com. "apps.example.com/x"; do
	case_ "$bad is refused" "HTTPS_APPS_HOST=$bad"
	run dash.example.com
	check '[ $status = 1 ] && [[ $said == *"not a host name"* ]]'
	check '[ -z "$(site)" ] && [ -z "$(origin)" ]'
	done_
done

for clash in dash.example.com AUTH.example.com; do
	case_ "$clash, another name in .env, is refused" "HTTPS_APPS_HOST=$clash"
	run dash.example.com
	check '[ $status = 1 ] && [[ $said == *"a name of their own"* ]]'
	done_
done

case_ "without HTTPS_HOST apps stay off" HTTPS_APPS_HOST=apps.example.com
run ""
check '[ $status = 0 ] && [[ $said == *"stay off"* ]] && [[ $said == *APPS= ]]'
check '[ -z "$(site)" ]'
done_

case_ "a marked file follows a new name" HTTPS_APPS_HOST=apps2.example.com OPENARITY_APPS_ORIGIN=https://apps.example.com
printf '%s\n%s\n' "$APPS_SITE_MARK" "$legacy" > "$dir/caddy/sites/apps.caddy"
run dash.example.com
check '[ $status = 0 ] && [[ "$(site)" == *"apps2.example.com {"* ]]'
check '[ "$(origin)" = https://apps2.example.com ]'
done_

case_ "a marked file goes with its name, and the origin with it" OPENARITY_APPS_ORIGIN=https://apps.example.com
printf '%s\n%s\n' "$APPS_SITE_MARK" "$legacy" > "$dir/caddy/sites/apps.caddy"
run dash.example.com
check '[ $status = 0 ] && [ -z "$(site)" ] && [ -z "$(origin)" ]'
done_

case_ "the first version's file is adopted when its name is asked for" HTTPS_APPS_HOST=apps.example.com OPENARITY_APPS_ORIGIN=https://apps.example.com
printf '%s\n' "$legacy" > "$dir/caddy/sites/apps.caddy"
run dash.example.com
check '[ $status = 0 ] && [ "$(head -n 1 "$dir/caddy/sites/apps.caddy")" = "$APPS_SITE_MARK" ]'
done_

case_ "the first version's file is left, and said so, when no name is asked for" OPENARITY_APPS_ORIGIN=https://apps.example.com
printf '%s\n' "$legacy" > "$dir/caddy/sites/apps.caddy"
run dash.example.com
check '[ $status = 0 ] && [ "$(site)" = "$legacy" ] && [ "$(origin)" = https://apps.example.com ]'
check '[[ $said == *"no mark"* ]]'
done_

for variant in other-origin crlf blank-line; do
	case_ "a file in the first version's shape but not its bytes ($variant) is refused" HTTPS_APPS_HOST=apps.example.com OPENARITY_APPS_ORIGIN=https://apps.example.com
	case $variant in
	other-origin) printf '%s\n' "$legacy" | sed 's/^apps\./other./' > "$dir/caddy/sites/apps.caddy" ;;
	crlf) printf '%s\n' "$legacy" | sed $'s/$/\r/' > "$dir/caddy/sites/apps.caddy" ;;
	blank-line) printf '%s\n\n' "$legacy" > "$dir/caddy/sites/apps.caddy" ;;
	esac
	before=$(site)
	run dash.example.com
	check '[ $status = 1 ] && [[ $said == *"not written by this script"* ]] && [ "$(site)" = "$before" ]'
	done_
done

case_ "a hand-written file is refused when a name is asked for" HTTPS_APPS_HOST=apps.example.com
printf '%s\n' "$hand" > "$dir/caddy/sites/apps.caddy"
run dash.example.com
check '[ $status = 1 ] && [ "$(site)" = "$hand" ] && [ -z "$(origin)" ]'
done_

case_ "a hand-written file is never deleted"
printf '%s\n' "$hand" > "$dir/caddy/sites/apps.caddy"
run dash.example.com
check '[ $status = 0 ] && [ "$(site)" = "$hand" ]'
done_

case_ "a hand-set origin with no site file is left, and said so" OPENARITY_APPS_ORIGIN=https://apps.example.com
run dash.example.com
check '[ $status = 0 ] && [ "$(origin)" = https://apps.example.com ] && [[ $said == *"no site file here serves it"* ]]'
done_

case_ "a hand-set origin without HTTPS is left quietly" OPENARITY_APPS_ORIGIN=http://localhost:21120
run ""
check '[ $status = 0 ] && [ "$(origin)" = http://localhost:21120 ] && [ "$said" = "${nl}APPS=" ]'
done_

exit "$failed"
