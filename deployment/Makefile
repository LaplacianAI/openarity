# deployment — run the stack locally.
#
#   make           list targets
#   make up        dependencies only, brain on your machine
#   make staging   everything in containers, OIDC, published image, real OpenBao
#
# Every target is a docker compose invocation that is otherwise long enough to
# be retyped wrongly. The compose files hold the actual configuration; this
# file only names the combinations that make sense.

COMPOSE := docker compose -f docker-compose.yml

# Three overlays and a profile, composed by the targets below.
#
#   IMAGE runs the published image instead of building one, which is the
#   difference between testing what CI produced and testing your own tree.
#   OIDC adds authentik. DEX is the same job in one small container, from a
#   committed config file rather than an API call — the light path for a
#   laptop, where OIDC is the staging one. They are alternatives: two issuers
#   on one stack means the brain trusts one and rejects the other's tokens.
#   BAO swaps the in-memory OpenBao for the one with file
#   storage and a seal that opens itself. OBJECTS adds SeaweedFS and creates the
#   bucket. PROFILE opts the brain and its migrate step in — without it the
#   stack is dependencies only.
#
#   OBJECTS is left out of the everyday local targets on purpose. Attachments
#   are not built yet, and a store nothing writes to is a container to remember
#   to stop. staging includes it: OBJECTS_BACKEND=memory is refused outside
#   development, so a staging brain needs a real store to point at or it does
#   not start.
#
#   A target that omits BAO defines `openbao` in dev mode, so running one
#   while the real OpenBao is up asks compose to replace it. up, dev and image
#   are the fast local loop and use dev mode deliberately; `make bao` is the
#   same loop against the real one.
#
#   DEX is absent from down, ps and destroy for the reason LITELLM and
#   OMNIROUTE are: its `:?` guard on the password hash is interpolated for the
#   whole file before compose looks at which service was asked for, so
#   including it would make stopping the stack require a credential. `make
#   dex-down` stops it; its volume holds refresh tokens and nothing else.
#   LITELLM and OMNIROUTE are the two model gateways, and they are
#   alternatives rather than a pair: each publishes a gateway the brain reaches
#   at one URL, so running both means choosing which one that URL names. They
#   are deliberately absent from down, ps and destroy — their :? guards would
#   make stopping the stack require both sets of credentials, which is the same
#   trap $(BAO) already documents.
#   OLLAMA is a local embedding model for either gateway to route to. It has
#   no credentials and so no guards, which is why it is in down, ps and
#   destroy where the gateways are not.
#   SEARXNG is a search engine for the hub's web_search. Its :? guard on the
#   secret keeps it out of down, ps and destroy for the gateways' reason.
#   It is also the one overlay that changes a brain service: the worker joins
#   its network, so a later target without it (dev, image) puts the worker
#   back on the default network alone. `make searxng` again reattaches it.
IMAGE     := -f docker-compose.image.yml
LITELLM   := -f docker-compose.litellm.yml
OMNIROUTE := -f docker-compose.omniroute.yml
OLLAMA    := -f docker-compose.ollama.yml
SEARXNG   := -f docker-compose.searxng.yml
# The same sum as deploy.sh's, so that whichever of them comes next replaces
# SearXNG for settings that changed, and for nothing else.
export SEARXNG_SETTINGS_SUM := $(shell cksum < searxng/settings.yml | tr ' ' -)
# staging takes SearXNG when .env opts into it, as deploy.sh does, so a stack
# brought up by hand matches a deployed one.
STAGING_SEARXNG := $(if $(shell grep -Eq "^SEARXNG_SECRET=[^\"'[:space:]]" .env 2>/dev/null && echo y),$(SEARXNG))
#   A BROWSER is the one a team's runs drive, chosen by name: lightpanda,
#   headless-shell, browserless or steel. Like SearXNG it puts the worker on
#   its network, and Browserless's :? guard on its token keeps it out of down,
#   ps and destroy for the same reason. staging takes the one BROWSER_STACK
#   names in .env, as deploy.sh does.
BROWSERS        := lightpanda headless-shell browserless steel
BROWSER_STACK   := $(shell sed -n 's/^BROWSER_STACK=\([a-z-]*\).*/\1/p' .env 2>/dev/null)
STAGING_BROWSER := $(if $(filter $(BROWSER_STACK),$(BROWSERS)),-f docker-compose.$(BROWSER_STACK).yml)
#   GRAFANA is the stack's logs: Loki, Alloy and Grafana, kept on this
#   machine. Optional, and only for a deployment with no logging of its own:
#   the brain logs JSON to stdout, which any collector can read. Its :? guard
#   on the admin password keeps it out of down, ps and destroy, as SearXNG's
#   does; `make grafana-down` stops it.
GRAFANA   := -f docker-compose.logs.yml
STAGING_GRAFANA := $(if $(shell grep -Eq "^GRAFANA_ADMIN_PASSWORD=[^\"'[:space:]]" .env 2>/dev/null && echo y),$(GRAFANA))
OIDC    := -f docker-compose.authentik.yml
DEX     := -f docker-compose.dex.yml
BAO     := -f docker-compose.openbao.yml
OBJECTS := -f docker-compose.objects.yml
# WhatsApp's role runs when .env has WHATSAPP_ENABLED=1; it is one more brain
# service, so every target that starts the brain starts it too.
WHATSAPP := $(if $(shell grep -Eq "^WHATSAPP_ENABLED=1([[:space:]]|$$)" .env 2>/dev/null && echo y),--profile whatsapp)
PROFILE := --profile brain $(WHATSAPP)

# The bootstrap has to reach a running OpenBao before its AppRole exists, and
# the overlay's `:?` guards are interpolated for the whole file before compose
# looks at which service was asked for. These get past interpolation; nothing
# below ever starts the brain with them.
# via env, not a bare assignment prefix: BAO_EXEC is expanded inside a shell
# variable in bao-approle, and there a leading VAR=value is read as a command
# name rather than an assignment.
BOOTSTRAP := env OPENARITY_SECRETS_APPROLE_ID=bootstrap OPENARITY_SECRETS_APPROLE_SECRET=bootstrap

# Stops short of the service name on purpose: docker compose exec takes its
# flags before it, so a -e appended after "openbao" becomes part of the
# command the container runs rather than an environment variable.
BAO_EXEC := $(BOOTSTRAP) $(COMPOSE) $(BAO) exec -T -e BAO_ADDR=http://127.0.0.1:8200
BAO_KEYS := openbao/keys/init-keys.json

.DEFAULT_GOAL := help

## help: list available targets
help:
	@grep -hE '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'

# The only target that works from a bare clone. Everything below assumes the
# setup already happened — .env, and two OpenBao keys that are gitignored —
# and stops on its first line without it.
#
#   PROVIDER=dex|authentik   skip the question
#   BUILD=1                  build the brain from this tree, not the image
## start-docker: set up whatever is missing and bring the whole stack up
start-docker:
	@./start-docker.sh

## up: dependencies only — Postgres, Redis, FalkorDB, OpenBao in dev mode
up:
	$(COMPOSE) up -d

## objects: add SeaweedFS and create the bucket — for the object store tests
#
# The live tests in internal/objects/s3 skip unless they are pointed at a
# store, which this prints the settings for.
objects:
	$(COMPOSE) $(OBJECTS) up -d seaweedfs seaweedfs-bucket
	@printf '\n%s\n%s\n%s\n%s\n\n' \
	  "export BRAIN_TEST_S3_ENDPOINT=http://127.0.0.1:19000" \
	  "export BRAIN_TEST_S3_BUCKET=$${OBJECTS_BUCKET:-openarity}" \
	  "export BRAIN_TEST_S3_ACCESS_KEY=$${OBJECTS_ACCESS_KEY:-openarity}" \
	  "export BRAIN_TEST_S3_SECRET_KEY=$${OBJECTS_SECRET_KEY:-openarity-dev-secret}"

# ---------------------------------------------------------------------------
# Dex. One container and a config file in git, for a login that works on a
# fresh clone with nothing clicked. See README.md — authentik stays the
# staging provider, and running both at once is choosing which issuer the
# brain rejects.

## dex-hash: print a bcrypt hash for DEX_PASSWORD_HASH — reads the password on stdin
#
# Not a flag: a password in an argument is in your shell history and in `ps`
# for every user on the machine.
dex-hash:
	@command -v htpasswd >/dev/null 2>&1 || { \
	  echo "htpasswd is not installed. Either install it (apache2-utils),"; \
	  echo "or run:  docker run --rm -it httpd:2.4-alpine htpasswd -nBC 10 ''"; \
	  exit 1; }
	@printf 'password: ' >&2
	@stty -echo 2>/dev/null; read -r pw; stty echo 2>/dev/null; echo >&2; \
	  printf '\n# Add to deployment/.env. Single-quoted: the hash contains $$.\n'; \
	  printf "DEX_PASSWORD_HASH='%s'\n\n" "$$(htpasswd -nbBC 10 '' "$$pw" | cut -d: -f2)"

## dex: dependencies and the brain against dex — needs DEX_PASSWORD_HASH
dex:
	$(COMPOSE) $(DEX) $(PROFILE) up -d --build
	@printf '\n%s\n%s\n\n' \
	  "dex        http://$${BIND_ADDR:-127.0.0.1}:$${DEX_PORT:-5556}" \
	  "discovery  http://$${BIND_ADDR:-127.0.0.1}:$${DEX_PORT:-5556}/.well-known/openid-configuration"

## dex-down: stop dex, keeping its volume
dex-down:
	$(COMPOSE) $(DEX) stop dex

# ---------------------------------------------------------------------------
# Model gateways. Both answer OpenAI chat completions, so the brain speaks one
# protocol either way and the choice is a URL rather than a code path.
#
#             image      idle RAM   boot    database
#   litellm    1.2 GB      968 MB   ~40s    its own Postgres
#   omniroute  4.14 GB     648 MB   ~15s    none, SQLite in a volume
#
# Neither is in the default stack. The brain's own image is 14 MB, and either
# of these is the largest thing in the deployment by a wide margin.

## litellm: add the LiteLLM gateway and its dashboard — needs .env
litellm:
	$(COMPOSE) $(LITELLM) up -d litellm-postgresql litellm
	@printf '\n%s\n%s\n\n' \
	  "dashboard  http://127.0.0.1:$${LITELLM_PORT:-14000}/ui" \
	  "gateway    http://127.0.0.1:$${LITELLM_PORT:-14000}/v1"

## litellm-down: stop LiteLLM and its Postgres, keeping the volume
litellm-down:
	$(COMPOSE) $(LITELLM) stop litellm litellm-postgresql

## omniroute: add the OmniRoute gateway and its dashboard — needs .env
omniroute:
	$(COMPOSE) $(OMNIROUTE) up -d omniroute
	@printf '\n%s\n%s\n\n' \
	  "dashboard  http://127.0.0.1:$${OMNIROUTE_PORT:-20128}/dashboard" \
	  "gateway    http://127.0.0.1:$${OMNIROUTE_PORT:-20128}/v1"

## omniroute-down: stop OmniRoute, keeping its volume
omniroute-down:
	$(COMPOSE) $(OMNIROUTE) stop omniroute

# ---------------------------------------------------------------------------
# A local embedding model. The brain asks the gateway for vectors and the
# gateway asks this, so nothing here is the brain's configuration: see
# README.md for registering it in LiteLLM or OmniRoute.
#
# The pull is inside the target because a server with no model answers every
# embedding request with a 404 that reads like a wrong URL.

## ollama: add a local embedding model — `make ollama model=mxbai-embed-large` for another
ollama: model ?= nomic-embed-text
ollama:
	$(COMPOSE) $(OLLAMA) up -d --wait ollama
	$(COMPOSE) $(OLLAMA) exec -T ollama ollama pull $(model)
	@printf '\n%s\n%s\n\n' \
	  "ollama     http://$${BIND_ADDR:-127.0.0.1}:$${OLLAMA_PORT:-11434}" \
	  "gateways   http://ollama:11434  (on the compose network)"

## ollama-down: stop Ollama, keeping its models
ollama-down:
	$(COMPOSE) $(OLLAMA) stop ollama

# ---------------------------------------------------------------------------
# A search engine for the hub's web_search, with no account and no key. The
# worker dials it on a network of its own at a fixed address, which is the one
# address MCP_PRIVATE_NETWORKS has to name; see docker-compose.searxng.yml.
#
# A running worker is recreated onto that network. One not running is left
# alone, so this works with the brain on the host too.

## searxng: add SearXNG for web_search — needs SEARXNG_SECRET in .env
searxng:
	$(COMPOSE) $(SEARXNG) up -d --wait searxng
	@if [ -n "$$($(COMPOSE) $(PROFILE) ps -q worker)" ]; then \
	  $(COMPOSE) $(SEARXNG) $(PROFILE) up -d --no-deps worker; \
	fi
	@printf '\n%s\n%s\n%s\n\n' \
	  "searxng    http://$${BIND_ADDR:-127.0.0.1}:$${SEARXNG_PORT:-18080}" \
	  "teams      oa teams settings set <team> --search searxng --search-url http://searxng:8080" \
	  "worker     OPENARITY_MCP_PRIVATE_NETWORKS=172.31.255.250/32"

## searxng-down: stop SearXNG
searxng-down:
	$(COMPOSE) $(SEARXNG) stop searxng

# ---------------------------------------------------------------------------
# A browser for the team's runs. The worker dials it on a network of its own
# at a fixed address, which is the one address MCP_PRIVATE_NETWORKS has to
# name; each docker-compose.<name>.yml says which, and what it measured.
#
# A running worker is recreated onto that network, as for SearXNG.

## browser: add a self-hosted browser — `make browser name=lightpanda`, or headless-shell, browserless (needs BROWSERLESS_TOKEN) or steel
browser:
	@case " $(BROWSERS) " in *" $(name) "*) ;; *) \
	  echo "name= is one of: $(BROWSERS)" >&2; exit 2;; esac
	$(COMPOSE) -f docker-compose.$(name).yml up -d --wait $(name)
	@if [ -n "$$($(COMPOSE) $(PROFILE) ps -q worker)" ]; then \
	  $(COMPOSE) -f docker-compose.$(name).yml $(PROFILE) up -d --no-deps worker; \
	fi
	@printf '\n%s\n%s\n\n' \
	  "$(name)    on its own network; its address and the team setting are in docker-compose.$(name).yml" \
	  "worker     OPENARITY_MCP_PRIVATE_NETWORKS needs that address, as a /32"

## browser-down: stop a self-hosted browser — `make browser-down name=lightpanda`
browser-down:
	@case " $(BROWSERS) " in *" $(name) "*) ;; *) \
	  echo "name= is one of: $(BROWSERS)" >&2; exit 2;; esac
	$(COMPOSE) -f docker-compose.$(name).yml stop $(name)

# ---------------------------------------------------------------------------
# The stack's logs in Grafana, kept on this machine for seven days. Alloy
# reads every container of the project through a read-only socket proxy; see
# docker-compose.logs.yml. A deployment with logging of its own leaves this
# off and points its collector at the containers' stdout instead.

## grafana: add Loki, Alloy and Grafana for the stack's logs — needs GRAFANA_ADMIN_PASSWORD in .env
grafana:
	$(COMPOSE) $(GRAFANA) up -d --wait grafana alloy disk-usage
	@printf '\n%s\n%s\n\n' \
	  "grafana    http://$${GRAFANA_BIND:-$${BIND_ADDR:-127.0.0.1}}:$${GRAFANA_PORT:-13000}  (admin, GRAFANA_ADMIN_PASSWORD)" \
	  "dashboard  Openarity / Openarity brain"

## grafana-alerts: create the alert rules in Grafana, or put them back — see logs/grafana/alerts.py
grafana-alerts:
	@GRAFANA_ADMIN_PASSWORD="$$(sed -n 's/^GRAFANA_ADMIN_PASSWORD=//p' .env | tail -1)" \
	  GRAFANA_URL="$${GRAFANA_URL:-http://127.0.0.1:$$(sed -n 's/^GRAFANA_PORT=//p' .env | tail -1 | grep . || echo 13000)}" \
	  python3 logs/grafana/alerts.py

## grafana-down: stop Loki, Alloy, Grafana and disk-usage, keeping the logs
grafana-down:
	$(COMPOSE) $(GRAFANA) stop grafana alloy loki socket-proxy disk-usage

# ---------------------------------------------------------------------------

## dev: dependencies and the brain, built from your working tree
dev:
	$(COMPOSE) $(PROFILE) up -d --build

## image: dependencies and the brain, from the image CI published
image:
	$(COMPOSE) $(IMAGE) $(PROFILE) up -d

# The only target that runs every production choice at once: the published
# image, OIDC instead of the development token, and a real OpenBao instead of
# the in-memory one. The last is not optional here — a production-like stack
# whose secret store forgets everything on restart is the same trap in a
# different place, and running this alongside a real OpenBao without $(BAO)
# tries to replace it with the dev-mode container.
#
# It refuses to start without OPENARITY_SECRETS_APPROLE_ID and _SECRET, which
# is the point. See OPENBAO.md; `make bao-approle` prints them.
## staging: published image, authentik, real OpenBao and SeaweedFS — needs .env
staging:
	$(COMPOSE) $(OIDC) $(IMAGE) $(BAO) $(OBJECTS) $(STAGING_SEARXNG) $(STAGING_BROWSER) $(STAGING_GRAFANA) $(PROFILE) up -d

## restart: recreate every running container, keeping volumes
restart:
	$(COMPOSE) $(OIDC) $(IMAGE) $(PROFILE) restart

## pull: fetch a newer published image without restarting anything
pull:
	$(COMPOSE) $(IMAGE) $(PROFILE) pull

## ps: what is running, and on which ports
ps:
	@$(COMPOSE) $(OIDC) $(OBJECTS) $(OLLAMA) $(IMAGE) $(PROFILE) ps

## logs: follow the brain — `make logs service=authentik-server` for another
logs: service ?= brain
logs:
	$(COMPOSE) $(OIDC) $(OBJECTS) $(OLLAMA) $(IMAGE) $(PROFILE) logs -f $(service)

## down: stop everything. Volumes survive, so data does too
down:
	$(COMPOSE) $(OIDC) $(OBJECTS) $(OLLAMA) $(IMAGE) $(PROFILE) down --remove-orphans

# Named destroy rather than `clean`: it deletes the databases, authentik's
# configuration and every secret in OpenBao. There is no undo and nothing
# warns you, so the target says what it does.
## destroy: down, and delete every volume — databases, authentik, OpenBao
destroy:
	$(COMPOSE) $(OIDC) $(OBJECTS) $(OLLAMA) $(IMAGE) $(PROFILE) down --remove-orphans --volumes

# ---------------------------------------------------------------------------
# A real OpenBao. See OPENBAO.md — these three run once, in this order, and
# then never again.

## bao-up: start the real OpenBao (file storage, auto-unsealing)
bao-up:
	$(BOOTSTRAP) $(COMPOSE) $(BAO) up -d openbao

## bao-init: initialise a fresh OpenBao and save its recovery keys
bao-init:
	@test -f openbao/keys/unseal.key || { \
	  echo "openbao/keys/unseal.key is missing. Create it first:"; \
	  echo "  openssl rand -out deployment/openbao/keys/unseal.key 32"; \
	  exit 1; }
	@test $$(wc -c < openbao/keys/unseal.key) -eq 32 || { \
	  echo "openbao/keys/unseal.key must be exactly 32 bytes — the static seal"; \
	  echo "takes an AES-256 key and rejects any other length."; exit 1; }
	@test ! -f $(BAO_KEYS) || { \
	  echo "$(BAO_KEYS) exists — refusing to re-init."; \
	  echo "Re-initialising a store that holds secrets orphans every one of them."; \
	  exit 1; }
	@# -recovery-shares, not -key-shares. Under any auto-unseal OpenBao rejects
	@# secret_shares outright and returns recovery keys instead; unseal_keys_b64
	@# comes back as [], so anything grepping for it gets null.
	@# Via a temporary file. A redirection straight to $(BAO_KEYS) creates it
	@# before the command runs, so a failed init leaves an empty file behind
	@# and the refusal above then blocks every retry.
	@$(BAO_EXEC) openbao bao operator init -recovery-shares=1 -recovery-threshold=1 \
	  -format=json > $(BAO_KEYS).tmp || { rm -f $(BAO_KEYS).tmp; exit 1; }
	@chmod 600 $(BAO_KEYS).tmp
	@mv $(BAO_KEYS).tmp $(BAO_KEYS)
	@echo "wrote deployment/$(BAO_KEYS) — recovery keys and the root token."
	@echo "Back it up somewhere that is not a backup of the data volume."

## bao-status: is OpenBao initialised, and is it sealed?
bao-status:
	@$(BAO_EXEC) openbao bao status || true

## bao-approle: enable KV v2 and mint the brain's AppRole — prints two .env lines
bao-approle:
	@test -f $(BAO_KEYS) || { echo "run make bao-init first"; exit 1; }
	@ROOT=$$(jq -r .root_token $(BAO_KEYS)); \
	  BAO="$(BAO_EXEC) -e BAO_TOKEN=$$ROOT openbao bao"; \
	  $$BAO secrets enable -path=secret kv-v2 >/dev/null 2>&1 || true; \
	  $$BAO auth enable approle >/dev/null 2>&1 || true; \
	  $$BAO policy write brain /openbao/config/policy-brain.hcl >/dev/null; \
	  $$BAO write auth/approle/role/brain token_policies=brain \
	    token_ttl=1h token_max_ttl=4h >/dev/null; \
	  echo "# Add these to deployment/.env — they are credentials, not config."; \
	  echo "OPENARITY_SECRETS_APPROLE_ID=$$($$BAO read -field=role_id auth/approle/role/brain/role-id)"; \
	  echo "OPENARITY_SECRETS_APPROLE_SECRET=$$($$BAO write -f -field=secret_id auth/approle/role/brain/secret-id)"

# A token is checked against its policy by name on every request, so a policy
# written again takes effect for the brain's existing token at once: no new
# AppRole, no restart. bao-approle writes it too, and also mints a second
# secret, which is not what a changed file calls for.
## bao-policy: write policy-brain.hcl to the running OpenBao again — after the file changes
bao-policy:
	@test -f $(BAO_KEYS) || { echo "run make bao-init first"; exit 1; }
	@ROOT=$$(jq -r .root_token $(BAO_KEYS)); \
	  $(BAO_EXEC) -e BAO_TOKEN=$$ROOT openbao bao policy write brain /openbao/config/policy-brain.hcl

## bao: dependencies and the brain against the real OpenBao
bao:
	$(COMPOSE) $(BAO) $(PROFILE) up -d --build

.PHONY: help up objects dex dex-hash dex-down litellm litellm-down \
        omniroute omniroute-down ollama ollama-down searxng searxng-down browser browser-down grafana grafana-down dev image staging restart \
        pull ps logs down destroy bao-up bao-init bao-status bao-approle \
        bao-policy bao
