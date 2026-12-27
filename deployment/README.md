# Deployment

Nothing here is required to develop the brain — `go run ./cmd/brain` against a
local Postgres is enough. These files exist so the dependencies are reproducible
and so a deployment is a starting point rather than a blank page.

## From a clone

```sh
cd deployment
make start-docker
```

It asks which identity provider you want, generates everything that is
missing, brings the whole stack up, waits until the brain answers, and prints
the address and the sign-in.

That is the only target that works on a machine which has never run this
before. Everything in the next section assumes the setup already happened —
`.env` is not in git, and neither are the two OpenBao keys, so a clone has
none of them and `make staging` stops on its first line.

What it generates, and only when it is absent:

| | |
| --- | --- |
| `.env` | from `.env.example`, with every secret filled |
| `BIND_ADDR` | this machine's LAN address — see below |
| `DEX_PASSWORD_HASH` | a passphrase, hashed, printed once |
| `openbao/keys/unseal.key` | 32 random bytes |
| `openbao/keys/init-keys.json` | `bao init` |
| the brain's AppRole | `bao approle`, written into `.env` |
| authentik's OAuth provider | over its API, if you chose authentik |

Run it twice and the second run changes nothing, apart from minting a fresh
`secret_id` — a credential with a lease, so reissuing it is the cheap path to
a stack whose store was rebuilt.

```sh
make start-docker PROVIDER=dex    # do not ask
make start-docker BUILD=1         # build the brain from this tree, not the image
```

The stack it brings up is a staging one: OIDC only, no development token, the
real OpenBao rather than the in-memory one, and SeaweedFS for attachments.

**It publishes on your LAN address, not loopback.** A token carries the issuer
that minted it and the brain rejects one that disagrees, so the browser and
the brain have to reach the provider at the same address — and on a laptop
that rules out `127.0.0.1`, because the container's loopback is not the
browser's. The identity provider and Postgres are therefore reachable from
your network while the stack is up. On an untrusted network, run the brain on
the host instead and leave `BIND_ADDR` alone.

A `BIND_ADDR` of `0.0.0.0` is a fine thing to publish on and not an address
anything can reach — `start-docker` uses the LAN address for every URL it
writes in that case, because an issuer or a callback containing `0.0.0.0`
leaves the brain retrying discovery against nothing.

## Commands

The compose invocations below are long enough to be retyped wrongly, so the
combinations that make sense have names. All of these need the setup above to
have happened once:

```sh
cd deployment
make            # list targets
make up         # dependencies only — the normal loop, brain on your machine
make dev        # and the brain, built from your working tree
make image      # and the brain, from the image CI published
make dex        # and dex: OIDC from a committed config, one small container
make staging    # image plus authentik: OIDC only, no development token
make objects    # add SeaweedFS and create the bucket — for the object store tests
make ollama     # add a local embedding model, for the graph
make searxng    # add SearXNG, a search engine for the hub's web_search
make browser name=lightpanda   # add a browser for runs: or headless-shell, browserless, steel
make grafana    # add Loki, Alloy and Grafana for the stack's logs (optional)
make ps         # what is running, and on which ports
make logs       # follow the brain; make logs service=authentik-server
make down       # stop everything, keeping the data
make destroy    # and delete every volume
```

`make up`, `make dev` and `make image` are the exception: they run with the
development token and the in-memory OpenBao, so they need no `.env` at all.
It is `dex` and `staging` that do.

The raw commands still work and are what the rest of this file shows, because
the flags are the explanation.

## Local development

```sh
docker compose -f deployment/docker-compose.yml up -d
cd apps/brain
go run ./cmd/brain migrate up
OPENARITY_DEV_TOKEN=letmein OPENARITY_SUPER_ADMINS=dev go run ./cmd/brain
```

Ports match the defaults in `internal/config`, so nothing else needs setting.
OpenBao holds the brain's secrets. FalkorDB holds the graph, once an embedding
model is named — see [The graph](#the-graph). Redis is running but unused: it
is here so the day it is needed, that is configuration rather than archaeology.

If you already run Postgres or Redis on your machine, the published ports
collide. Every one of them can be moved without editing the file:

```sh
POSTGRES_PORT=15432 REDIS_PORT=16379 docker compose -f deployment/docker-compose.yml up -d
```

`POSTGRES_PORT`, `REDIS_PORT`, `FALKORDB_PORT`, `OPENBAO_PORT`, `API_PORT` and
`WEBHOOK_PORT` all work this way. Only the host side moves — the containers
still talk to each other on the standard ports.

OpenBao runs in dev mode here — in memory, unsealed, wiped on restart. For one
that survives a reboot, `deployment/docker-compose.openbao.yml` is an overlay
with file storage and a seal that opens itself. See
[OPENBAO.md](OPENBAO.md).

SeaweedFS is not started by the everyday targets. Nothing writes attachments yet,
so a store nobody uses is a container to remember to stop — `make objects` adds
it when the object store tests need one:

```sh
cd deployment && make objects
```

It listens on 19000, with the console on 19001. Not 9000, which authentik
already takes in this stack. `make objects` prints the four `BRAIN_TEST_S3_*`
exports the live tests skip without.

To run the brain in a container too:

```sh
docker compose -f deployment/docker-compose.yml --profile brain up -d --build
```

That profile also runs a `migrate` service to completion first, the same shape
as the init container in `k8s/deployment.yaml`. Without it the brain comes up
healthy against an empty schema and every route returns 500.

## Authentication

The brain speaks OIDC to exactly one provider. That is deliberate: an
organisation wanting Google *and* GitHub *and* LDAP puts an identity provider in
front and lets it federate, rather than teaching every service about every
provider.

Authentik is the reference, not a dependency. Keycloak, Okta, Entra and Auth0
all work — the brain only needs discovery at
`<issuer>/.well-known/openid-configuration`. Dex is not hypothetical here:
`docker-compose.dex.yml` runs it, and it is the lighter of the two providers
this directory ships. See [A lighter provider](#a-lighter-provider).

### Step 1 — pick an address before you start

A token carries the issuer that minted it, and the brain rejects one whose
issuer is not the value it was configured with. Everything that talks to
authentik — your browser, and the brain — must therefore reach it at the *same*
address.

On a laptop that rules out `127.0.0.1`: the browser's loopback is not the
container's. `host.docker.internal` does not resolve on macOS hosts either. Use
the machine's LAN address:

```sh
LAN_IP=$(ipconfig getifaddr en0)        # macOS
LAN_IP=$(hostname -I | cut -d' ' -f1)   # Linux
echo "$LAN_IP"
```

Put it in `deployment/.env`, as the address `LAN_IP` holds. Every published
port moves with it, and the compose files still default to loopback for anyone
who does not set it:

```sh
BIND_ADDR=192.168.1.20
```

This does expose authentik and Postgres to your network for as long as the
stack is up. That is the trade for a browser login that works; on an untrusted
network, run the brain on the host instead and leave `BIND_ADDR` alone.

### Step 2 — start authentik

```sh
cd deployment
cp .env.example .env                       # then fill in both secrets
docker compose -f docker-compose.yml -f docker-compose.authentik.yml up -d
```

The out-of-box setup flow (`/if/flow/initial-setup/`) **returns 404 in current
versions**. Bootstrap the admin instead, before the first start — these are
read once, when authentik initialises its database:

```sh
cat >> .env <<'EOF'
AUTHENTIK_BOOTSTRAP_PASSWORD=choose-something
AUTHENTIK_BOOTSTRAP_TOKEN=a-long-random-string
AUTHENTIK_BOOTSTRAP_EMAIL=you@example.com
EOF
```

That creates `akadmin` with that password, and an API token you can use
immediately. If authentik has already initialised, delete its volume and start
again — `docker volume rm openarity_authentik-database`.

### Step 3 — create the provider and application

The UI works, but four fields decide whether login works well and they are easy
to miss. Doing it over the API makes them explicit:

```sh
TOKEN=$(sed -n 's/^AUTHENTIK_BOOTSTRAP_TOKEN=//p' .env | tail -1)
HOST=http://$LAN_IP:9000

# The flows and the signing certificate authentik ships with.
curl -s -H "Authorization: Bearer $TOKEN" \
  "$HOST/api/v3/flows/instances/?designation=authorization"
curl -s -H "Authorization: Bearer $TOKEN" \
  "$HOST/api/v3/flows/instances/?designation=invalidation"
curl -s -H "Authorization: Bearer $TOKEN" \
  "$HOST/api/v3/crypto/certificatekeypairs/"

# The scopes a token may carry, by the names authentik ships them under.
SCOPES=$(curl -s -H "Authorization: Bearer $TOKEN" \
  "$HOST/api/v3/propertymappings/provider/scope/?page_size=100" | jq -c '[.results[]
    | select(.managed // "" | test("oauth2/scope-(openid|profile|email|offline_access)$")) | .pk]')

curl -s -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  "$HOST/api/v3/providers/oauth2/" -d '{
    "name": "openarity",
    "authorization_flow": "<default-provider-authorization-implicit-consent pk>",
    "invalidation_flow": "<default-provider-invalidation-flow pk>",
    "client_type": "public",
    "grant_types": ["authorization_code", "refresh_token"],
    "signing_key": "<the self-signed certificate pk>",
    "sub_mode": "user_username",
    "redirect_uris": [{"matching_mode": "strict", "url": "http://localhost:8080/callback"}],
    "property_mappings": '"$SCOPES"'
  }'

# The application, for the pk the provider call printed.
PROVIDER=0
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  "$HOST/api/v3/core/applications/" \
  -d '{"name": "Openarity", "slug": "openarity", "provider": '"$PROVIDER"'}'
```

The four that matter:

- **`grant_types` defaults to `[]`**, and an empty list refuses every login with
  `invalid_request` / "The request is otherwise malformed". The log line that
  explains it is `Invalid grant_type for provider`, and it is only in the
  authentik container's log — the browser sees nothing useful.
- **`invalidation_flow` is required** and cannot be null.
- **`sub_mode` decides what `sub` contains.** The default, `hashed_user_id`,
  gives an opaque hash, so `OPENARITY_SUPER_ADMINS=akadmin` will never match and
  every privileged call returns 403. `user_username` puts the username there.
  Either is fine — just know which you chose before setting super admins.
- **`property_mappings` defaults to `[]`** over the API, though the UI fills some
  in. The dashboard and `oa` ask for `profile`, `email` and `offline_access`, and
  a provider without them drops them silently: people have no name, so an agent
  may call them "someone", no email, and a session that cannot renew itself.

  `offline_access` is a refresh token, which renews a login's hour-long access
  token. It lasts the provider's `refresh_token_validity`, 30 days unless you set
  it, **and each renewal starts that again**: a login ends after 30 days unused,
  and one in use never ends by itself. Deleting the person's live token
  (`DELETE /api/v3/oauth2/refresh_tokens/<id>/`; the ones already spent are
  `revoked`) ends it, and the access token they hold lasts out its hour. To do
  without, take the scope off the provider: everyone then signs in again every
  hour. Running `make start-docker` puts it back, and says so.

A **public** client means no secret to distribute, which is what a CLI and a
browser both want. Authentik then requires PKCE, so a hand-built authorize URL
needs `code_challenge` and `code_challenge_method=S256`.

Confirm discovery before going further:

```sh
curl -s "$HOST/application/o/openarity/.well-known/openid-configuration" | jq .issuer
```

### Step 4 — point the brain at it

```sh
# Unquoted heredoc: $LAN_IP has to expand, because compose reads .env
# literally and would take the variable name as the address.
CLIENT_ID=$(curl -s -H "Authorization: Bearer $TOKEN" \
  "$HOST/api/v3/providers/oauth2/?name=openarity" | jq -r '.results[0].client_id')
cat >> .env <<EOF
OPENARITY_OIDC_ENABLED=true
OPENARITY_OIDC_ISSUER=http://$LAN_IP:9000/application/o/openarity/
OPENARITY_OIDC_AUDIENCE=$CLIENT_ID
OPENARITY_SUPER_ADMINS=akadmin
OPENARITY_DEV_TOKEN=
EOF

docker compose -f docker-compose.yml -f docker-compose.authentik.yml --profile brain up -d
```

`OPENARITY_DEV_TOKEN=` empty turns the shared token off, so the only way in is a
real one. The issuer must match `jq .issuer` above **exactly**, trailing slash
included.

Swapping providers is those four settings and nothing else — no code, no
migration. `OPENARITY_SUPER_ADMINS` matches the `sub` claim, not an email
address, and the value differs between providers even for the same person.

### Step 5 — log in

The brain is an API; nothing in it performs a login. `oa login` does, using the
OAuth device flow — it reads the issuer and client id from the brain's own
`/auth/config`, so nothing is configured twice:

```sh
oa context create staging --server "http://$LAN_IP:21120"
oa login
oa whoami
```

The provider needs three things for this to work, and
[QUICKSTART.md](QUICKSTART.md) has them in order: a **public** client, the
device code and `refresh_token` grants, and a flow with designation *Stage
Configuration* selected as the brand's **Default code flow** — authentik ships
none, so the code page 404s until you make one.

Any other OIDC client works too; the brain only ever sees a bearer token.

A first login creates the user row with no memberships. Whoever is listed in
`OPENARITY_SUPER_ADMINS` can then create a team and add the first member.

### When nobody can be listed yet

`OPENARITY_SUPER_ADMINS` matches the `sub` claim, which means it has to be
written *before* anyone logs in, by somebody who already knows what their
subject will be. Authentik's default `sub_mode` makes that an opaque hash you
can only read out of a token you do not have yet, and a personal install with
no identity provider has no subject at all.

`OPENARITY_BOOTSTRAP_FIRST_USER=true` answers it from the other end: while the
install has no super admin — no row holding the grant, and nothing named in
`SUPER_ADMINS` — the next successful login is granted one, permanently.

```sh
OPENARITY_BOOTSTRAP_FIRST_USER=true go run ./cmd/brain
```

Four things are worth knowing before using it:

- **Both halves are required.** If `SUPER_ADMINS` names anybody, the flag does
  nothing. A deployment that names its admins has already answered the
  question, and a flag inherited from an image must not override it.
- **The window closes by itself** the moment a super admin exists, so nothing
  has to remember to turn it off. Leaving it set simply stops mattering.
- **The guard is "no super admin", not "no users".** An ordinary member logging
  in before the operator does costs nothing; the next login still finds the
  install unowned. The empty-table version of this guard would brick the
  install in that case, with no way out but an `UPDATE` by hand.
- **Erasing the only admin reopens it.** `brain reap` deletes user rows, so an
  install whose sole administrator is erased becomes unowned again and the next
  login claims it. That is the right answer for the single-user machine the
  flag exists for, and the reason it is off by default.

The brain says so at startup while the window is open:

```text
level=WARN msg="BOOTSTRAP_FIRST_USER is set and this install has no super
admin: the next successful login will be granted one, and the grant is
permanent" api_bind=127.0.0.1:21120
```

Compose and the Kubernetes manifests leave it unset. It is for the installer
that provisions a personal machine, where there is no operator to write a
subject into a file.

### Making it reproducible

None of the above is code. A provider created through the API or the UI lives
only in that container's database, so a colleague cloning the repository starts
from nothing. Authentik's answer is **blueprints** — YAML applied at startup
from `/blueprints` — and moving this configuration into one is the right next
step before anyone else uses this stack.

**The discovery document is fetched once, at startup.** An issuer that is
unreachable then is a failed boot rather than a degraded service — the brain
refuses to start rather than accept tokens it cannot verify.

## A lighter provider

Everything above is four screens of setup for a login on a laptop, and the
result cannot be committed. `docker-compose.dex.yml` is the other end of that
trade:

|                          | authentik                        | dex                       |
| ------------------------ | -------------------------------- | ------------------------- |
| images                   | 1.2 GB, twice, plus Postgres     | 141 MB                    |
| containers               | server, worker, database         | one                       |
| its own state            | a Postgres volume                | refresh tokens, in SQLite |
| where the provider lives | that container's database        | `dex/config.yaml`, in git |
| setup                    | bootstrap admin, three API calls | none                      |

The last row is the one that matters. Dex has no admin UI to click through, so
`make dex` on a fresh clone produces the provider described in the file rather
than an empty one waiting to be configured. That closes the gap the section
above ends on.

It buys that by not being an identity provider in the sense authentik is: the
users are three lines of YAML, there is no self-service, no MFA and no groups
administration. Dex federates — point `connectors:` at Google, GitHub or LDAP
and it becomes a front for those. **Authentik stays the staging provider.**

Run one or the other. Two issuers on one stack means the brain trusts whichever
it was configured with and rejects the other's tokens.

```sh
cd deployment
make dex-hash >> .env       # reads the password on stdin
make dex
```

Step 1 above still applies — a token carries its issuer, so `BIND_ADDR` has to
be the address your browser *and* the brain both reach dex at. Then four lines,
which `.env.example` carries commented out:

```sh
OPENARITY_OIDC_ENABLED=true
OPENARITY_OIDC_ISSUER=http://$LAN_IP:5556
OPENARITY_OIDC_AUDIENCE=openarity
OPENARITY_SUPER_ADMINS=CiQwZDFlOWYzYy02YTUyLTRmNWQtOGI3MS0yYzRlNmE4ZDBmMTMSBWxvY2Fs
```

No trailing slash, unlike authentik's issuer. The super admin value is dex's
opaque `sub` for the dev user — there is no `sub_mode` to make it readable, but
dex derives it from the `userID` pinned in `dex/config.yaml`, so it is the same
string after deleting the volume and logging in again. That is why it can be
committed rather than read back after every reset.

Log in with `dev@openarity.local` and the password you hashed.

The dashboard signs in against dex too, with authorization code and PKCE. Two
things in `dex/config.yaml` exist only for that, and both are templated from
`DASHBOARD_ORIGIN` so they follow `BIND_ADDR`:

- **`web.allowedOrigins`.** The dashboard is served by the brain on another
  port, so its calls to dex — discovery, and the token exchange — are
  cross-origin and a browser will not send them without the header. `oa login`
  never needed this: a CLI is not subject to the same-origin policy.
- **`/ui/callback` among the client's `redirectURIs`,** the same trap as
  `/device/callback` above and with the same symptom.

Reach the dashboard at `127.0.0.1`. Web Crypto — which PKCE needs for its S256
challenge — exists only in a secure context, and plain HTTP to a LAN address is
not one. `oa login` works from anywhere.

### Three things that cost an hour each

All three fail in ways that do not name themselves, and all three are already
handled in the committed files — they are here because the next person to edit
those files will undo one of them.

- **Dex does not expand environment variables in its config.** Not partially:
  `$DEX_ISSUER` and `${DEX_ISSUER}` both reach dex as literal text, and an
  issuer whose value is `$DEX_ISSUER` is parsed as a URL with that path, so
  *every* route including `/healthz` returns 404 with nothing in the log. The
  compose file substitutes `ISSUER_URL` with `sed` before dex starts. The
  password uses dex's own `hashFromEnv`, which is a per-field escape hatch
  rather than general expansion.
- **`/device/callback` must be in the client's `redirectURIs`.** Dex redirects
  to it internally to finish the device flow and validates it like any other
  redirect, so omitting it fails `oa login` at the password page with
  *"Unregistered redirect_uri"*. This is dex's version of authentik's empty
  `grant_types`, except the browser says so instead of only the container log.
- **Quote the hash in `.env`.** Compose reads an unquoted `$2y$10$…` as
  variable references and hands dex a hash missing three characters.

## Erasure

`brain reap` completes the deletions Postgres cannot finish on its own — the
attachment bytes in the object store and the secrets in the vault.

The `worker` service runs it on a schedule, and it belongs to the `brain`
profile, so `make dev`, `make image` and `make staging` all start one. It
sweeps every fifteen minutes and replays the ticks it missed while it was down.
In Kubernetes that is `k8s/worker.yaml`.

The one-shot command still works and needs none of that, which is exactly why
it is kept:

```sh
docker compose -f docker-compose.yml run --rm --no-deps brain reap
```

`--no-deps` is not optional on a schedule. The `brain` service depends on the
`migrate` service completing, so without it every sweep re-runs migrations —
two things owning the schema, fifteen minutes apart. In a running deployment
Postgres is already up and the schema is already applied.

[SCHEDULING.md](SCHEDULING.md) covers both routes, the four Kubernetes
`CronJob` defaults that are wrong if you would rather the cluster owned the
clock, and what the durable runtime costs.

## The graph

Agents, MCP tools and skills are copied into FalkorDB so they can be found by
meaning rather than by name. Postgres stays the truth: the graph is an index
over it, one graph per team, and it can be dropped and rebuilt at any time.

It is off until an embedding model is named. Three settings turn it on, and
the worker says so at start when they are missing:

```sh
OPENARITY_EMBEDDING_BASE_URL=http://ollama:11434/v1   # anything answering OpenAI's /embeddings
OPENARITY_EMBEDDING_MODEL=nomic-embed-text            # as that server names it
OPENARITY_EMBEDDING_DIMENSIONS=768                    # the width of its vectors
```

### A model on this machine

```sh
make ollama                      # start Ollama, wait for it, pull nomic-embed-text
make ollama model=mxbai-embed-large
make ollama-down                 # stop it; the models stay in its volume
```

The image is 2.8 GB to download and the model 274 MB. With the model loaded
the container holds about 380 MB. It needs no account and no key, and nothing
leaves the machine.

Ollama answers OpenAI's `/v1/embeddings` itself, so for local work the brain
can point straight at it, as above, with no gateway in between. Measured
against the pinned image:

```text
POST /v1/embeddings  {"model":"nomic-embed-text","input":["a","b"]}
  200  two vectors of 768, each carrying its index
POST /v1/embeddings  {"model":"no-such-model", ...}
  404  {"error":{"message":"model \"no-such-model\" not found, try pulling it first"}}
```

That 404 is why the pull is inside `make ollama`: a server with no model
answers every request the way a wrong URL would.

Through a gateway the request is the same and only the names change: the URL
is the gateway's, and the model is whatever the gateway calls it. In LiteLLM
that is an entry in `litellm/config.yaml`:

```yaml
  - model_name: nomic-embed-text
    litellm_params:
      model: ollama/nomic-embed-text
      api_base: http://ollama:11434
```

with `OPENARITY_EMBEDDING_BASE_URL=http://litellm:4000/v1`. In OmniRoute it is
a provider added in the dashboard with the same base URL. A gateway wants a
key, and so does a provider reached directly:

```sh
OPENARITY_EMBEDDING_BASE_URL=https://api.openai.com/v1
OPENARITY_EMBEDDING_API_KEY=sk-your-key
OPENARITY_EMBEDDING_MODEL=text-embedding-3-small
OPENARITY_EMBEDDING_DIMENSIONS=1536    # the model's own width; the brain does not ask for a shorter one
```

The key is sent as a bearer token, appears in no log line, and is refused at
boot if it carries a space or a line break — the usual sign of a paste that
picked up a newline. It is an environment variable like the database password
is, so in production it comes from wherever the rest of the environment does.

The chat models have an endpoint and a key of their own,
`OPENARITY_LLM_BASE_URL` and `OPENARITY_LLM_API_KEY`, because they are often a
different service. Nothing in the brain calls it until the agent runtime does.

The direct path to Ollama is the one exercised in this repository's tests and
the run below; the gateway entries are the gateways' own configuration, and a
provider with a key has not been run from here.

### What a run looks like

With those settings, a brain and a worker running, and a team holding three
skills, one MCP server and an agent granted the server and one skill:

```text
worker    "Graph drained" projected=11 failed=0

GRAPH.QUERY team:<id> "MATCH (a:Agent)-[r]->(n) RETURN a.name, type(r), labels(n)[0], n.name"
          triage  GRANTED    Toolkit  deepwiki
          triage  HAS_SKILL  Skill    pdf-reader

nearest skills to "pull the totals out of an xlsx file"
          spreadsheet-analyst   0.427
          pdf-reader            0.520
          release-notes         0.526
```

The score is a distance, so smaller is nearer. The first drain comes within
about a minute and a half of the worker starting, and one a minute after that.

### Rebuilding

Every team, or one, with `TEAM_ID` set to its id:

```sh
docker compose -f docker-compose.yml run --rm --no-deps brain graph rebuild
docker compose -f docker-compose.yml run --rm --no-deps brain graph rebuild --team "$TEAM_ID"
```

A rebuild drops a team's graph and builds it again from Postgres, embedding
everything. It is what changing the embedding model requires, because the
index is built for one width: a worker started with a new width leaves the
graph alone and says to run this. It is safe beside a running worker — the
two take turns — and it exits non-zero if any team could not be rebuilt.

Two things the worker's log says, and what they mean:

- **`The graph is behind`**, every quarter of an hour while the oldest pending
  change is more than fifteen minutes old. The age is the signal, never the
  count: a busy import is hundreds of rows a minute old.
- **`a change was not projected`**, with the row it names. A warning the first
  three times, since it is usually something arriving out of order, and an
  error after.

## Web search

The hub's `web_search` asks the provider a team chooses in its settings:
Brave, Tavily or Firecrawl with a key, or a SearXNG of your own with none.
`make searxng` runs one, here for the team `platform`:

```sh
openssl rand -hex 32                      # SEARXNG_SECRET in .env
make searxng
oa teams settings set platform --search searxng --search-url http://searxng:8080
```

The worker refuses to dial a private address unless
`OPENARITY_MCP_PRIVATE_NETWORKS` names it, and SearXNG's address is private.
So SearXNG sits on a network of its own, shared only with the worker, at
`172.31.255.250`, and that one address is what to name:

```sh
OPENARITY_MCP_PRIVATE_NETWORKS=172.31.255.250/32
```

Naming the compose network instead would let any URL a team saves reach
Postgres and OpenBao too. With the brain on your machine rather than in a
container, SearXNG is at `http://127.0.0.1:18080` and the address to name is
`127.0.0.1/32`, which opens every loopback port the same way: for local work
only.

SearXNG asks the public engines from this machine's address, so a busy team
can be rate-limited by them; Brave and Tavily are the answer then. `make dev`
and `make image` recreate the worker without the search network, and `make
searxng` again puts it back.

## A browser

A team's runs can drive a browser, hosted or one of your own. `make browser
name=<one>` runs one beside the brain, each on a network of its own shared
only with the worker, as SearXNG is:

| `name=` | Memory after a page, measured | Address to name | A team saves |
| --- | --- | --- | --- |
| `lightpanda` | about 63 MiB | `172.31.255.242/32` | `--browser lightpanda --browser-url ws://lightpanda:9222` |
| `headless-shell` | about 300 MiB | `172.31.255.218/32` | `--browser cdp --browser-url http://172.31.255.218:9222` |
| `browserless` | about 600 MiB | `172.31.255.234/32` | `--browser browserless --browser-url ws://browserless:3000`, its token as the key |
| `steel` | about 980 MiB | `172.31.255.226/32` | `--browser steel --browser-url http://steel:3000` |

Name the address in `OPENARITY_MCP_PRIVATE_NETWORKS`, comma-separated from
any other. Browserless needs `BROWSERLESS_TOKEN` in `.env`; the others ask no
one for a key, which is why nothing but the worker shares their network.
Lightpanda refuses a request by a name it was not told, and headless-shell
one by any name at all, which is why its URL is an address. Staging, and
`deploy.sh`, add the one `BROWSER_STACK` names in `.env`.

Each of these networks, and SearXNG's, gives the worker an address only from
the top half of the /29 (`ip_range`), never the browser's. Without that, a
worker recreated while the browser was down takes the browser's address, and
the browser cannot start again: every later `up` of it fails with "Address
already in use". Compose cannot add the range to a network made before it,
and refuses to recreate one the worker is on. So on a server set up earlier,
pull the checkout and then, before the next `make` or deploy, remove the
worker, then each pinned service you run and its network:

```sh
docker rm -f openarity-worker-1
docker rm -f openarity-searxng-1    && docker network rm openarity_search
docker rm -f openarity-lightpanda-1 && docker network rm openarity_browser-lightpanda
```

Headless-shell, Browserless and Steel are the same with their names:
`openarity-headless-shell-1` and `openarity_browser-headless-shell`, and so
on. A network you never made answers "not found", which is fine. Then start
them again as you usually do (`make searxng`, `make browser name=<one>`), or
on staging, run the next deploy. Runs stop until the worker is back. A staging
deploy that meets an old network refuses before it changes anything, and
says so.

The brain pauses every request a page's tab makes and lets through only
public addresses, but the browser looks a name up again itself, and some of
what a page does is never paused. So the browser's network is `internal`: it
routes nowhere, not to the host, not to `169.254.169.254`, not to the
internet. Its one way out is a proxy the worker serves on it
(`OPENARITY_BROWSER_PROXY_BIND=0.0.0.0:3128`, set by the overlay), which the
browser is started pointed at, as `http://worker:3128`. The proxy dials public
addresses only, and decides on the address it connects to: a name that
answers one way to the brain and another to the browser is never looked up
by the browser at all.

Measured with each of the four, on Docker Desktop, a page asking for:

| Address | Without the proxy | Through it |
| --- | --- | --- |
| `https://example.com/` | no name resolves | loaded |
| a container on the browser's network | reached | refused |
| `169.254.169.254`, the host | no route | refused |
| `169.254.169.254.nip.io`, `localtest.me` (public names, private answers) | no name resolves | refused |

The proxy dials ports 80, 443, 8080 and 8443 only, so it relays no mail,
SSH or scan from the host's address; a site on any other port is refused. It
holds 512 requests and tunnels at once for every browser on the network
together, and closes a tunnel that has carried nothing for five minutes: a
page's event stream or websocket that stays silent longer than that is cut,
and the page reconnects as it would after any dropped connection.

> **Browserless: the proxy is in the URL a team saves.** Browserless takes
> Chrome's flags only from the address it is dialed at, so its overlay cannot
> set them. Save the URL its overlay shows, with `--proxy-server` and
> `--proxy-bypass-list` in it. Saved without them, the browser loads nothing
> and every page read comes back empty or as an error. The brain adds the
> token to that URL's query, so the flags stay.

Before turning an overlay on:

- **Sites on other ports stop loading.** A run that browsed a public site on
  `:3000`, `:5173` or `:8000`, a staging one say, gets a 403 naming the four
  ports. Serve it on one of them.
- **Update the worker first, then the overlay.** A browser on the internal
  network with a worker that serves no proxy, an older image or an empty
  `OPENARITY_BROWSER_PROXY_BIND`, reaches nothing. It fails closed, and says
  nothing more than a page that never loads.
- **Never publish port 3128, and never run the worker with host
  networking.** The proxy asks no one for a key: it is safe only because
  nothing but the browser's network reaches it. The overlays bind it on every
  network the worker joins, `0.0.0.0:3128`, and publish nothing.
- **A browser's port published to the host stops working.** An internal
  network has no route to the host; the brain reaches the browser over the
  network the overlay gives them both.
- **One worker per network address.** A port already taken stops the worker
  at start, naming `BROWSER_PROXY_BIND`. Workers in containers of their own
  each bind their own; two on the host's network collide, and the one that
  lost restarts, with Docker's growing delay, until the port is free.
- **A proxy that stops stops the worker.** Its restart policy
  (`restart: unless-stopped`) brings it back with one. Every run the worker
  held stops with it, browser or not, and resumes from its last finished
  step, as after any restart or deploy.

Host firewall rules are no longer needed for these overlays. A browser run
another way needs the same: no route out but through a proxy like this one.
A hosted browser gets none of this: it resolves names on its provider's
network, so a name that answers differently there is still the gap
"DNS rebinding" in the web docs describes.

## Logs

The brain, the worker and a migration each log JSON lines to stdout (text in
development), one object a line with `time`, `level` and `msg`, and the fields
the line is about: `run`, `channel`, `team_id`, `err`.

**With a logging stack of your own,** leave this repository's out. Point your
collector at the containers' stdout, as it would for any container, and label
each line with its compose service (or pod). The dashboard
`logs/grafana/dashboards/brain.json` imports into any Grafana with a Loki
data source, chosen when it is imported; it expects a `service` label naming
the service (`brain`, `worker`, `migrate`) and, on those, `level` from the
line's JSON.

**With none,** `make grafana` runs one on this machine:

```sh
openssl rand -hex 32                      # GRAFANA_ADMIN_PASSWORD in .env
make grafana
```

Grafana is at `http://<BIND_ADDR>:13000`, signed in as `admin`, with the
**Openarity brain** dashboard: replies and notices given up, kicks left to the
sweep, files not kept, webhooks refused, warnings and errors by service, and
every line, searchable by a run's id. Loki keeps seven days. A small
`disk-usage` container logs how full the disk Loki writes to is every five
minutes, as Loki takes no lines once that disk is full.

Alerts are rules in Grafana, made by `make grafana-alerts` from
`logs/grafana/alerts.py`: runs stuck or left queued, replies given up, the
brain unreachable or the worker gone quiet, logs no longer reaching Loki or
its disk filling, the graph falling behind, cleanup that will not
drain, and token spend. They need a PostgreSQL data source on the `openarity`
database with a read-only user, added in Grafana, and they go where the
default notification policy sends them, so set a contact point there first.
Run it again to put a rule back. `GRAFANA_ROOT_URL` in `.env` is the address
a notification links to.

The **Openarity usage** dashboard reads the same PostgreSQL data source:
runs and how they ended, tokens by agent and team, run and queue times, the
largest delegation trees, the last failures with their errors, and channel
delivery. Its Team and Agent filters apply to every panel.

Alloy reads the containers through the Docker API, and the Docker socket is
root on the machine, so Alloy never holds it: a socket proxy does, and
answers only reads of containers, their logs and networks. The logs stay on
the machine: they hold addresses and ids. `make grafana-down` stops the four
and keeps what they hold; removing the password from `.env` keeps them out
of `make staging` and deploys.

## Kubernetes

```sh
kubectl apply -f deployment/k8s/
```

Read `secret.yaml` before applying it: the committed file is a template with a
placeholder DSN, and it is the one file here you should not use as-is. Nothing
here provides Postgres — these manifests assume one already exists at the host
in the DSN, whether that is a managed service or an operator.

**These have never run on a cluster.** They pass `kubeconform -strict`, which
checks them against the Kubernetes schema and nothing more: it cannot tell you
that an image pulls, that a probe passes, or that the init container ordering
behaves. The compose stack is the part that has been exercised end to end.

Three things in `deployment.yaml` are decisions rather than defaults:

- **Migrations run as an init container in every pod.** `brain migrate up`
  takes a Postgres advisory lock for its own migrations and another for the
  durable runtime's, whose library takes none, so replicas starting together
  serialise instead of racing. A pod therefore cannot serve traffic against a schema it
  has not applied.
- **Liveness never touches the database.** If it did, a Postgres blip would
  restart every pod simultaneously and turn a recoverable outage into a crash
  loop. Readiness is the probe that checks it, so an affected pod leaves the
  Service and returns on its own.
- **No CPU limit.** Throttling a latency-sensitive service to reclaim cycles it
  is not using costs tail latency and saves nothing.

For Authentik on Kubernetes, use the upstream Helm chart rather than anything
hand-written here — it owns the database migrations, the worker, and the
outpost lifecycle:

```sh
helm repo add authentik https://charts.goauthentik.io
helm install authentik authentik/authentik -f your-values.yaml
```

The brain's side is the same three settings as above, in `configmap.yaml`.

## Upgrade notes

Most releases need nothing beyond deploying the new image: a migration adds
before it takes away, so a new brain can roll beside an old one. A release
that cannot is listed here, newest first, with what to do.

### Upgrading across 20261231096300

`20261231096300` makes every schedule and watcher name the agent it runs, in
the release that stops using `hub`. A brain from before it still writes on the
new schema, and fails when it pauses one as `target_gone` or saves one run by
the hub; a change to the hub that it leaves waiting for a yes is ignored by the
new one. Stop every process running the old image (`brain`, `worker`, and
`whatsapp` where it runs), migrate, then start the new image. Do not roll it.

Each schedule and watcher the hub ran is given its team's hub agent. In a team
with none, the active ones pause as `no_agent` until their maker chooses an
agent. Before the upgrade, on the schema as it is, this lists those teams; give
each a hub agent first (`team_settings.hub_agent_id`) to keep theirs running:

```sql
SELECT x.team_id, count(*) AS would_pause FROM (
  SELECT team_id FROM schedules WHERE hub AND status = 'active'
  UNION ALL
  SELECT team_id FROM watchers WHERE hub AND status = 'active'
) x
LEFT JOIN team_settings s ON s.team_id = x.team_id
WHERE s.hub_agent_id IS NULL
GROUP BY x.team_id;
```

From then on that agent runs them as itself, not as the hub: `delegate` to the
whole team, `plan`, and the web and browser tools come only from its own
settings (`delegation: team`, `web`, `browser`). One whose objective needs
those stays active and does less without them, so give them to the agent before
the upgrade. This lists each hub agent that would run some, with how many:

```sql
SELECT a.team_id, a.name, count(*) AS runs FROM (
  SELECT team_id FROM schedules WHERE hub AND status IN ('active', 'paused')
  UNION ALL
  SELECT team_id FROM watchers WHERE hub AND status IN ('active', 'paused')
) x
JOIN team_settings s ON s.team_id = x.team_id
JOIN agents a ON a.id = s.hub_agent_id
GROUP BY a.team_id, a.name;
```

The API and `oa` change too. A request that sends `hub` is refused and `--hub`
is gone, and creating a schedule or watcher needs an agent, so an older `oa`
creates one only with `--agent`. Upgrade `oa`, and change scripts that relied
on either.

The commands to stop, migrate and start are those of `20261231093300` below,
with this release's image: with compose, from the published image, and on
Kubernetes. With `deployment/staging/deploy.sh`, which stops nothing first, the
old image serves on the new schema from the migration until the recreate, with
the failures above; stop those processes before running it to have none.

### Upgrading across 20261231093300

`20261231093300` drops `channels.answers_in` and `channels.trigger_word`,
which a brain from before it reads and writes on every channel, and
`20261231093650` makes every bot and custom channel name an agent, which an
older brain does not. Stop every process running the old image (`brain`,
`worker`, and `whatsapp` where it runs), migrate, then start the new image.
Do not roll it.

Before it, on the schema as it is, the first query must return no rows: each
team it lists stops `20261231093650` until its channels have an agent
(`team_settings.hub_agent_id` is enough). The second is advisory: each team
it lists may have old dashboard conversations that `20261231093655` leaves
with no agent, answered by nobody and told so. Give it a hub agent first to
keep them answered.

```sql
SELECT t.id FROM teams t
LEFT JOIN team_settings s ON s.team_id = t.id
WHERE s.hub_agent_id IS NULL
  AND (t.deleted_at IS NULL OR NOT EXISTS (SELECT 1 FROM agents a WHERE a.team_id = t.id))
  AND EXISTS (SELECT 1 FROM channels c WHERE c.team_id = t.id AND c.provider <> 'dashboard');

SELECT DISTINCT x.team_id FROM sessions x
JOIN channels c ON c.id = x.channel_id AND c.provider = 'dashboard'
LEFT JOIN team_settings s ON s.team_id = x.team_id
WHERE s.hub_agent_id IS NULL AND NOT x.builder
  AND x.schedule_id IS NULL AND x.watcher_id IS NULL;
```

From then on a team's hub agent answers its channels as itself, not as the
hub: `delegate` to the whole team, `plan`, the web and browser tools and
scheduling come only from its own settings (`delegation: team`, `web`,
`browser`, `schedule`). Give it those before the upgrade if its channels
relied on them.

With compose, from the repository's root, have the new image before
stopping anything. The services in
`docker-compose.yml` are built (`build:`, no `image:`), and `run` and `up`
reuse whatever image is already built, so building first keeps an old brain
from starting on the new schema and the migration from running the old
code:

```sh
export COMPOSE_FILE=deployment/docker-compose.yml COMPOSE_PROFILES=brain,whatsapp
docker compose build migrate brain worker whatsapp
docker compose stop brain worker whatsapp
docker compose run --rm migrate
docker compose up -d brain worker whatsapp
```

From the published image, add the image file. It pulls on every step, so
pin `BRAIN_TAG` first, as `deploy.sh` pins a digest: with `latest`, a merge
between two steps would run the migration and the brain from different
images. The tag is `sha-` and a full 40-character commit, which the recipe
below holds as a placeholder: put in the release's commit. Only a commit to
`main` that touched what the image is built from publishes one (see
[Images](#images)); when the release's did not, use the last one before it
that did.

```sh
export COMPOSE_FILE=deployment/docker-compose.yml:deployment/docker-compose.image.yml
export COMPOSE_PROFILES=brain,whatsapp BRAIN_TAG=sha-0123456789abcdef0123456789abcdef01234567
docker compose pull migrate brain worker whatsapp
docker compose stop brain worker whatsapp
docker compose run --rm migrate
docker compose up -d brain worker whatsapp
```

Leave `whatsapp` out, of the services and of `COMPOSE_PROFILES`, where it
does not run.

On Kubernetes, the brain's init container migrates as each pod starts; the
worker has none, so it starts once the brain is up:

```sh
kubectl scale deploy/brain deploy/brain-worker --replicas=0
kubectl apply -f deployment/k8s/deployment.yaml
kubectl rollout status deploy/brain
kubectl apply -f deployment/k8s/worker.yaml
```

`deployment/staging/deploy.sh` stops nothing first: it migrates, then
recreates the brain, the worker and the WhatsApp process. The old image keeps
serving from the migration until the recreate, on the new schema, so a
channel's message in that window can fail; the platforms that retry deliver
it again.

Afterwards, every channel of a provider with bots has one:

```sql
SELECT c.id, c.provider FROM channels c
WHERE c.provider NOT IN ('custom', 'dashboard')
  AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.channel_id = c.id);
```

## What is not here yet

A HorizontalPodAutoscaler, a PodDisruptionBudget, a NetworkPolicy, and an
Ingress you can apply as-is. All of them depend on the cluster they are going
into — an Ingress written against nginx is wrong on Gateway API, and a
NetworkPolicy is wrong wherever the CNI does not enforce it. They belong in
whatever overlay or chart wraps these manifests.

The Ingress has an example, `k8s/examples/ingress-nginx.yaml`, for
ingress-nginx and cert-manager. `kubectl apply -f deployment/k8s/` does not
pick it up. Something like it is required rather than optional: the dashboard
signs in only over HTTPS, or at 127.0.0.1.

## Images

Every push to `main` that touches what the image is built from (the brain,
the dashboard, the SDKs, the sandbox and their Dockerfiles: the workflow's
`paths`) publishes one, built from the `Dockerfile` here by
[`publish-image.yml`](../.github/workflows/publish-image.yml):

```text
ghcr.io/laplacianai/openarity-brain:latest
ghcr.io/laplacianai/openarity-brain:sha-<commit>
```

**Pin the `sha-` tag in anything you deploy.** `latest` is a moving label — it
points at a different image tomorrow, which leaves no name for the one that was
working today. That is the whole reason both tags exist, and it is why
`k8s/deployment.yaml` referencing `:latest` is a placeholder rather than a
recommendation.

The workflow publishes and nothing more. It names no host and no environment,
because which tag a deployment follows, and when it picks one up, belongs to
whoever runs it.
