# Staging: main, or a pull request someone has read

One server runs the `make staging` stack (authentik, OpenBao, SeaweedFS,
Postgres, FalkorDB) once. Only the brain changes:

- **A merge to main** builds and publishes the image (`publish-image.yml`),
  and staging runs it on the `openarity` database.
- **A pull request labelled `ok to deploy`** is built on GitHub's machines with
  no secrets (`staging-build.yml`), pushed as `openarity-brain:pr-<n>`, and
  takes staging (`staging-deploy.yml`) on the same database, so whatever was
  made on staging is still there.
- **New commits**, or reopening, remove the label. Staging keeps running the
  commit that was approved until somebody reads the new ones and labels it
  again.
- **Closing the pull request** returns staging to main (`staging-pr.yml`).

A pull request's migrations are applied to that one database and stay there.
Swapping back is still safe: goose skips a migration it has no file for, so
main's brain runs over a schema a step ahead, and applies its own newer ones
regardless. What a never-merged pull request leaves behind is its tables. On
staging that is a fair trade for keeping the data; when it is not, restore
from a backup or drop and recreate the database by hand.

One pull request holds staging at a time. A merge to main while one does is
recorded and deployed when that pull request is released.

## Why it is shaped like this

The repository is public, so anyone can open a pull request, and a pull
request can change the workflow files themselves.

- **Nothing from a pull request runs on the server, or near its key.** The
  build runs as a plain `pull_request` workflow: GitHub's runners, a
  read-only token, no secrets. The deploy runs as `workflow_run`, which always
  uses main's copy of the workflow, and only moves the built image as data.
- **There is no self-hosted runner.** On a public repository one is a machine
  that runs whatever a pull request's workflow says.
- **The label is the review, and approves one commit.** Adding it writes a
  commit status, `staging/approved`, on the head sha as it is at that moment
  (`staging-pr.yml`, running main's copy). The deploy ships only a sha that
  carries it, and only while the label is still on. The build workflow is not
  trusted for any of this: a pull request can rewrite it, and its own run uses
  its own copy, but a fork's token cannot write a status.
- **New commits, or reopening, take the label off.** Staging keeps running the
  approved commit; labelling again approves the new head.
- **The server's key can do four things.** It is an SSH forced command:
  `deploy.sh` reads `deploy`, `release` or `status` and refuses everything
  else, including a shell.
- **The image is pinned by digest**, so a tag moved after CI read it changes
  nothing.
- **The server's output stays on the server.** Actions logs on a public
  repository are public. Over SSH, `deploy.sh` writes what compose, curl and
  the brain print to `~/.openarity-staging/deploy.log` and answers CI with
  fixed text: one line for the outcome, what was deployed or why not, and a
  `warning:` line for each step it went on past, such as the logs stack not
  starting. Secrets are masked in logs, but an address printed by a tool is
  not a secret, so nothing would mask it.
- **Assume a deployed pull request is hostile.** Once it runs, its code can read
  everything the brain's environment holds. Give staging its own credentials:
  a model key with a spending cap, its own authentik, and nothing that reaches
  production.

## Setting up the server

Everything specific to the server — its address, its users, its keys —
belongs in the server's `deployment/.env` and in the `staging` environment's
secrets on GitHub. None of it goes in this repository.

### 1. The stack

On the server (Docker and the compose plugin installed, 8 GB of memory is
enough without the local embedding model):

```sh
sudo useradd --create-home --shell /bin/bash openarity
sudo usermod -aG docker openarity        # docker access is root-equivalent; this user is the deploy
sudo -iu openarity
git clone https://github.com/LaplacianAI/openarity.git
cd openarity/deployment
make start-docker                       # choose authentik, and a gateway
```

`make start-docker` writes `deployment/.env`, provisions authentik and
OpenBao, and starts the stack. Set `OPENARITY_ENVIRONMENT=staging` there if it
is not already, and give it a model key with a spending cap of its own.

Reach it over a private network rather than the internet: Tailscale, a
WireGuard tunnel, or `ssh -L`. authentik's issuer has to be the address
browsers use, so choose that address before provisioning it.

A browser signs in only from a secure context, so a dashboard opened at a
private address over plain HTTP refuses to. Either reach it through
`ssh -L 21120:<BIND_ADDR>:21120` and open `http://127.0.0.1:21120/ui`, or
give it HTTPS on two names you own:

1. In Cloudflare, add two **DNS only** (grey cloud) A records pointing at
   `BIND_ADDR`, one for the dashboard and one for authentik. A tailnet address
   is fine: the names resolve for anyone and connect only from inside.
2. Create an API token with **Zone → DNS → Edit** on that zone only.
3. In `deployment/.env`:

   ```sh
   HTTPS_HOST=<dashboard name>
   HTTPS_AUTH_HOST=<authentik name>
   CLOUDFLARE_API_TOKEN=<token>
   ```

4. Run `make start-docker PROVIDER=authentik` again. It starts Caddy, waits
   for both certificates, checks that authentik now calls itself `https://`,
   and moves the brain's issuer there.

Signing in again is needed afterwards: the issuer changed, so tokens from the
old one are refused.

A gateway's console can have a name of its own the same way. Add a third
DNS-only A record, then a site block for it, and run step 4 again:

```sh
mkdir -p caddy/sites
printf '%s\n' '<console name> {' '	reverse_proxy omniroute:20128' '}' > caddy/sites/omniroute.caddy
```

`caddy/sites/` is ignored by git, like `.env`. With the console on HTTPS,
`OMNIROUTE_BIND=127.0.0.1` in `.env` takes its plain-HTTP port off the
network; the brain reaches OmniRoute inside compose and is unaffected.

MCP Apps, tools that come with a screen of their own, need a name of their
own too: the dashboard frames each screen from it, so no screen ever runs on
the dashboard's name beside your sign-in. Add a DNS-only A record for it
like the others, then in `deployment/.env`:

```sh
HTTPS_APPS_HOST=<apps name>
```

and run step 4 again. It writes `caddy/sites/apps.caddy`, which sends the
name to the brain, reloads Caddy, waits for the name's certificate and sets
`OPENARITY_APPS_ORIGIN`; the brain answers that name with the apps' proxy
page and nothing else. The name must differ from the other two, and a
hand-written `apps.caddy` is left alone: the script stops and says so. If
the name has no certificate within five minutes (its A record missing,
say), the script turns apps off and carries on; add the record and run
step 4 again. Taking the line out and
running step 4 again turns apps off. An `OPENARITY_APPS_ORIGIN` set by hand,
for a name served some other way, is left as it is. Without it, a tool's
words stand in for its screen.

### Webhooks from the internet

Providers have to reach the webhook listener, which the steps above keep on
the private network along with everything else. A Cloudflare Tunnel exposes
that listener alone, with no port opened on the server:

1. In Cloudflare, **Zero Trust → Networks → Tunnels → Create a tunnel**,
   type cloudflared. Copy its token.
2. Give it one public hostname, one level under the zone (the tunnel's name
   is proxied, and the free certificate covers one level): service **HTTP**,
   URL **`brain:21121`**. Nothing else — the container can reach everything
   on the compose network.
3. In `deployment/.env`:

   ```sh
   CLOUDFLARE_TUNNEL_TOKEN=<token>
   HOOKS_HOST=<that hostname>
   ```

4. Run `make start-docker` again. It starts cloudflared and checks that
   `https://<HOOKS_HOST>/healthz` answers.

A provider then posts to `https://<HOOKS_HOST>/hooks/<provider>/<channel id>`.
Every request still has to carry a valid signature for its channel.

### Web search with SearXNG

Brave, Tavily and Firecrawl are public hosts, and a team only needs its key
in its settings. SearXNG runs on the server instead and is opted into in
`deployment/.env`:

```sh
SEARXNG_SECRET=<openssl rand -hex 32>
OPENARITY_MCP_PRIVATE_NETWORKS=172.31.255.250/32
```

From then on, `make staging` and every deploy include
`docker-compose.searxng.yml`. A deploy starts SearXNG if it is not running,
replaces it if `searxng/settings.yml` changed, and recreates the worker on its
network. A team chooses it with:

```sh
oa teams settings set <team> --search searxng --search-url http://searxng:8080
```

To turn it off, run `make searxng-down` first and then remove the secret.
The overlay needs the secret even to stop the container. Deploys check for
the secret on every run, so the next one leaves SearXNG out.

### Command servers with sandboxd

A command MCP server (`npx`, `uvx`) runs in a sandbox, never in the brain.
E2B and Daytona are hosts a team only needs a key for. sandboxd is the
self-hosted one, and on staging it runs **beside** the stack rather than in
it: on a rootless Docker daemon of its own, owned by a user of its own.

- **CI never touches it.** `deploy.sh` swaps the brain on the system daemon;
  sandboxd is reached by the URL a team saves, like E2B, so a deploy has
  nothing to restart.
- **Not the `openarity` user.** That user is in the `docker` group, which is
  root on the host. sandboxd runs whatever a team's server asks for, so its
  daemon belongs to a user with no other rights.
- **Not the whole stack on rootless.** That would mean moving every volume,
  and a rootless daemon cannot bind Caddy's 443.

```
system daemon (openarity, CI deploys here)     rootless daemon (sandboxd)
  brain, worker, postgres, ...  ── http + token ──▶  sandboxd :9090
                                                       └─ a room per server
```

1. As root, make the user and its daemon:

   ```sh
   sudo useradd --create-home --shell /bin/bash sandboxd
   sudo apt-get install -y docker-ce-rootless-extras uidmap
   sudo loginctl enable-linger sandboxd
   sudo -iu sandboxd
   echo 'export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/run/user/$(id -u)}' >> ~/.bashrc
   echo 'export DOCKER_HOST=unix://$XDG_RUNTIME_DIR/docker.sock' >> ~/.bashrc
   source ~/.bashrc
   dockerd-rootless-setuptool.sh install
   systemctl --user enable --now docker
   ```

   `sudo -iu` sets no `XDG_RUNTIME_DIR`, so without the first line
   `systemctl --user` fails and Docker looks for `unix:///docker.sock`.

2. As `sandboxd`, in a checkout of its own, set `deployment/.env`:

   ```sh
   SANDBOXD_TOKEN=<openssl rand -hex 32>
   SANDBOXD_BIND=<the server's private or tailnet address>
   SANDBOXD_DOCKER_SOCKET=/run/user/<id -u>/docker.sock
   SANDBOXD_MEMORY_BUDGET=2415919104   # 2.25 GiB across every room: three rooms of 768 MiB
   ```

   Only running rooms count against the memory budget: a conversation's
   workspace stops when its last run ends, keeping its files in a volume.
   A room made and not yet started counts too, while its start is under way
   or for ten minutes after it was made. A room more than an hour old that
   has no container, because its container was removed outside sandboxd
   (by a `docker container prune`, say), can never run again: sandboxd
   deletes it, network, workspace and all, and the brain makes a new one
   the next time it is needed.
   Every volume together is held to `SANDBOXD_DISK_BUDGET` (default 8 GiB);
   set it to what the disk can spare. When a new workspace needs disk the
   budget does not have, sandboxd deletes the stopped workspace room stopped
   longest, then the next, until it fits, across teams; running rooms are
   never touched, and if stopped rooms cannot free enough the create is still
   refused as busy. A deleted room's next resume is not found, so the brain
   replaces it. A workspace's own most is
   `SANDBOXD_WORKSPACE_MEMORY`, `SANDBOXD_WORKSPACE_CPUS` and
   `SANDBOXD_WORKSPACE_BYTES` (1.5 GiB, one CPU and 512 MiB by default); the
   compose file passes each of these through, and every other setting it
   lists.

   and start it:

   ```sh
   git clone https://github.com/LaplacianAI/openarity.git && cd openarity/deployment
   docker compose -f docker-compose.sandboxd.yml up -d --build
   curl -s "http://<SANDBOXD_BIND>:9090/healthz"               # 200
   ```

   sandboxd pulls the room image itself, the first time a room starts from
   it, and only from `SANDBOXD_IMAGES` (default
   `ghcr.io/laplacianai/openarity-sandbox`). The brain asks for the image
   built from its own commit, `:sha-<commit>` and the standard
   `:sha-<commit>-standard` (about 4 GB unpacked), which the default allows.
   Leave `SANDBOXD_PULL` unset here (see below).

3. As `openarity`, let the brain dial that one address, beside SearXNG's if
   it is there, in its `deployment/.env`:

   ```sh
   OPENARITY_MCP_PRIVATE_NETWORKS=172.31.255.250/32,<SANDBOXD_BIND>/32
   ```

   The next deploy, or `make staging`, picks it up.

4. A team chooses it in Settings → Sandbox (sandboxd, the address and the
   token; the brain chooses the image), or:

   ```sh
   printf %s "$SANDBOXD_TOKEN" | oa teams settings set <team> \
       --sandbox sandboxd --sandbox-url "http://<SANDBOXD_BIND>:9090" --sandbox-key-stdin
   ```

To update it, pull its checkout and `up -d --build` again; a newer room image
is pulled by the first room that needs it. Pruning keeps what a room names and
what sandboxd used in the last day (a restart forgets the day; the next room
then pulls once). `SANDBOXD_PULL` is only for references that never move, such
as a digest: a `:latest` there goes stale and is kept for good. Every image
under `SANDBOXD_IMAGES` is pruned, so name room-image repositories only, and
keep teams' own images in a registry. The rule is in
[apps/sandbox/AGENTS.md](../../apps/sandbox/AGENTS.md). A pull request
deployed to staging can read the brain's environment, the sandboxd token among
the team's secrets with it, and so can make rooms: keep the budget small and
the token staging's own.

### Logs in Grafana

Optional, as everywhere: leave it off if the logs go to a stack of your own
(see Logs in `deployment/README.md`). To keep them on the server, in
`deployment/.env`:

```sh
GRAFANA_ADMIN_PASSWORD=<openssl rand -hex 32>
```

and run `make grafana`. From then on `make staging` and every deploy include
`docker-compose.logs.yml`; a deploy starts the five if they are not running
and otherwise leaves them alone. Grafana is on the private network at
`GRAFANA_PORT` (13000), like the dashboard.

To give it an HTTPS name like the dashboard's and authentik's, add a DNS-only
A record for it pointing at `BIND_ADDR`, then a site block for it, and run
step 4 of the HTTPS setup above again, as for a gateway's console:

```sh
printf '%s\n' '<grafana name> {' '	reverse_proxy grafana:3000' '}' > caddy/sites/grafana.caddy
```

With that, `GRAFANA_BIND=127.0.0.1` in `.env` takes the plain-HTTP port off
the network. The name, like every other, stays in `caddy/sites/` and `.env`.

### 2. Keep the checkout on main

`deploy.sh`, the compose files and OpenBao's `policy-brain.hcl` are read
from this checkout, never from a pull request. Every deploy writes the policy
to OpenBao again before it swaps the brain, so a path the brain gained (a
team's sandbox key, say) is allowed by the time the brain uses it; a pull
request that adds one is refused it on staging until it merges and this
checkout has it. Update the checkout when main changes them:

```sh
sudo -iu openarity git -C ~/openarity pull --ff-only
```

### 3. The deploy key

On your own machine:

```sh
ssh-keygen -t ed25519 -N '' -C openarity-staging-ci -f staging-ci
```

On the server, as `openarity`, add the public half with the forced command:

```sh
cat >> ~/.ssh/authorized_keys <<EOF
command="$HOME/openarity/deployment/staging/deploy.sh",no-port-forwarding,no-agent-forwarding,no-X11-forwarding,no-pty $(cat staging-ci.pub)
EOF
```

Check it from your machine. The first command answers, the second is refused:

```sh
ssh -i staging-ci openarity@<server> status
ssh -i staging-ci openarity@<server> ls
```

### 4. GitHub

In **Settings → Environments**, create `staging`:

- **Deployment branches:** `main` only. Both privileged workflows run as main.
- **Secrets:**

  | Secret | Value |
  | --- | --- |
  | `STAGING_SSH_KEY` | the private half, `staging-ci` |
  | `STAGING_SSH_TARGET` | `openarity@<server>` |
  | `STAGING_SSH_PORT` | the SSH port, if it is not 22 |
  | `STAGING_SSH_KNOWN_HOSTS` | `ssh-keyscan -p <port> <server>`, checked against the server's own fingerprint |
  | `TS_OAUTH_CLIENT_ID`, `TS_OAUTH_SECRET` | only over Tailscale; see below |

- **Required reviewers** are optional: the label already is the review, and
  requiring approval would hold every merge to main as well.

In **Settings → Actions → General**, keep **Require approval for all
outside collaborators** for fork pull requests, and in **Issues → Labels**
create `ok to deploy`. Only people with triage access or above can add a
label.

The workflows only start once they are on main: `workflow_run` and
`pull_request_target` always run the default branch's copy.

### 5. A server on a tailnet

GitHub's runners are on the internet, so a server reachable only over
Tailscale needs the runner to join the tailnet for the one SSH call. It joins
as an ephemeral node tagged `tag:ci`, and the tailnet policy decides what that
tag can reach.

In the tailnet's access controls, let `tag:ci` reach the server's SSH port
and nothing else. With the server tagged `tag:staging`:

```json
"tagOwners": {
  "tag:ci":      ["autogroup:admin"],
  "tag:staging": ["autogroup:admin"]
},
"grants": [
  { "src": ["tag:ci"], "dst": ["tag:staging"], "ip": ["tcp:22"] }
]
```

Grants only add access, so this is narrow only if nothing else matches
`tag:ci`. The default policy's allow-all rule (`"src": ["*"]`) does; change
its source to `autogroup:member` so it covers people's devices and not tagged
ones.

Then, under **Settings → OAuth clients**, create a client with the
`auth_keys` write scope and the tag `tag:ci`, put its id and secret in the
`staging` environment as `TS_OAUTH_CLIENT_ID` and `TS_OAUTH_SECRET`, and set
the repository variable `STAGING_TAILSCALE` to `true`.

**Tailscale SSH must be off on the server.** It answers port 22 on the
tailnet address itself and never reads `authorized_keys`, so the forced
command, and everything it refuses, would not apply. The check in step 3
catches it: `ls` must be refused. `tailscale set --ssh=false` turns it off.

### 6. Using it

- Label a pull request `ok to deploy`. It is built and deployed, and the
  pull request says so.
- `ssh -i staging-ci openarity@<server> status` says what holds staging.
- A failed deploy says only that it failed. Why is in
  `~/.openarity-staging/deploy.log` on the server.
- A deploy that went on past a failed step, such as the logs stack not
  starting or old images not pruned, shows a warning on the run's summary.
- Changing a compose file or `deploy.sh` in a pull request does not change
  what that pull request is deployed with: the server uses main's.
