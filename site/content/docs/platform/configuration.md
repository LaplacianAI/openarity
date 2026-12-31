---
title: Configuration
---

The brain is configured by environment only — no files, no flags — every
variable prefixed `OPENARITY_`. It is checked at startup, and credentials are redacted
whenever it is printed. Everything has a working default but authentication: with none set,
the brain refuses to start rather than serve an open API.

| Variable                         | Default                     | What it does                     |
| -------------------------------- | --------------------------- | -------------------------------- |
| `OPENARITY_ENVIRONMENT`          | `development`               | Selects the log format           |
| `OPENARITY_LOG_LEVEL`            | `info`                      | `debug`, `info`, `warn`, `error` |
| `OPENARITY_API_BIND`             | `127.0.0.1:21120`           | API listener address             |
| `OPENARITY_WEBHOOK_BIND`         | `127.0.0.1:21121`           | Webhook listener address         |
| `OPENARITY_POSTGRES_DSN`         | see below                   | Relational store                 |
| `OPENARITY_FALKOR_DB_URL`        | `redis://127.0.0.1:6380`    | Graph store, once a model is set |
| `OPENARITY_REDIS_URL`            | `redis://127.0.0.1:6379`    | Cache and queues — not used yet  |
| `OPENARITY_OMNI_ROUTE_URL`       | `http://localhost:20128/v1` | Model router, for embeddings     |
| `OPENARITY_OIDC_ENABLED`         | `false`                     | Verify tokens against an IdP     |
| `OPENARITY_OIDC_ISSUER`          | empty                       | Issuer URL, required if enabled  |
| `OPENARITY_OIDC_AUDIENCE`        | `openarity`                 | Audience the token must carry    |
| `OPENARITY_DEV_TOKEN`            | empty                       | Shared token — development only  |
| `OPENARITY_SUPER_ADMINS`         | empty                       | Comma-separated token subjects   |
| `OPENARITY_BOOTSTRAP_FIRST_USER` | `false`                     | First login becomes super admin  |

The Postgres default is:

```text
postgres://postgres:postgres@localhost:5432/openarity?sslmode=disable
```

Secrets are never stored in Postgres or the graph. Rows hold secret-store path
references only.

## Skills, MCP servers and embeddings

Each can stay at its default.

| Variable                                  | Default | What it does                                                   |
| ----------------------------------------- | ------- | -------------------------------------------------------------- |
| `OPENARITY_SKILL_IMPORT_HOSTS`            | empty   | Hosts a skill zip may be imported from, besides GitHub         |
| `OPENARITY_SKILL_IMPORT_GITHUB_TOKEN_REF` | empty   | `path#key` of a GitHub token, to raise the rate limit          |
| `OPENARITY_MCP_PRIVATE_NETWORKS`          | empty   | CIDRs MCP discovery may reach, besides public addresses        |
| `OPENARITY_BROWSER_PROXY_BIND`            | empty   | Where the worker serves a self-hosted browser's one way out    |
| `OPENARITY_MCP_REGISTRY_URL`              | official | Where a team's builder looks MCP servers up; `none` turns it off |
| `OPENARITY_EMBEDDING_MODEL`               | empty   | The model that embeds agents, tools and skills for the graph   |
| `OPENARITY_EMBEDDING_DIMENSIONS`          | `0`     | The width of its vectors, `1` to `4096`; set with the model    |
| `OPENARITY_EMBEDDING_KEY_REF`             | empty   | `path#key` of the embedding key, when the model router needs it |

Discovering an MCP server's tools reaches public addresses only, so a team's
self-hosted server needs its range listed. A range touching link-local
(`169.254.0.0/16`, `fe80::/10`), where cloud metadata answers, is refused at
startup whatever is listed.

With no embedding model the worker runs no projector and says so when it
starts. The index is built for one model's width, so the two are set together,
and changing the model means `brain graph rebuild`.

The two `path#key` settings name a secret, never hold one. The shipped OpenBao
policy lets the brain read under `platform/` for exactly these.

## Teams

| Variable                     | Default | What it does                                                 |
| ---------------------------- | ------- | ------------------------------------------------------------ |
| `OPENARITY_TEAM_PURGE_AFTER` | `168h`  | How long a deleted team can be restored before it is erased  |

A Go duration, so it is written in hours: `168h` is a week, and `7d` is
refused. Anything outside `1h` to `2160h` (90 days) fails the start. A deleted
team's purge date is computed from it rather than stored, so changing it and
restarting moves every pending purge at once.

## Sandbox rooms

A team's command MCP servers (`npx`, `uvx`) run in rooms of the sandbox the team
chose in Settings. The brain makes a room on the first call to a server and
keeps it while it is used.

| Variable                           | Default | What it does                                                            |
| ---------------------------------- | ------- | ----------------------------------------------------------------------- |
| `OPENARITY_SANDBOX_IDLE`           | `30m`   | How long a room may go unused before the reaper stops or deletes it     |
| `OPENARITY_SANDBOX_IMAGE`          | empty   | The lite room image, in place of the one published with this brain      |
| `OPENARITY_SANDBOX_IMAGE_STANDARD` | empty   | The standard room image, in place of the one published with this brain  |

`OPENARITY_SANDBOX_IDLE` is a Go duration longer than zero; the reaper sweeps
every fifteen minutes, so a room goes at the first sweep after it has been idle
that long. A command server's room is deleted; a conversation's workspace is
stopped, keeping its files, and a team may set its own idle minutes in
Settings. A workspace also stops when its conversation's last run ends, and a
stopped one is deleted after the team's keep hours (24 by default).

Each team chooses its **room image** beside its provider, in Settings, through
the API or `oa teams settings set --room-image`:
`lite` (Node, Python and uv; every team's default), `standard` (lite with
Chromium, the office and PDF tools and Go), or `own`: an image the team builds
FROM one of these with the programs its skills call, named by
`--own-image`, so any tool that is skills plus a program runs. A brain refuses
a room whose image speaks an older room contract than it does, and says which
image to rebuild from; on sandboxd the image's repository must be under
`SANDBOXD_IMAGES`. How to build
one is in
[deployment/sandbox/examples/own-image](https://github.com/LaplacianAI/openarity/blob/main/deployment/sandbox/examples/own-image/README.md).
Standard needs a workspace of at least 768 MB; operators who cap room memory
in sandboxd should leave at least that.
Changing it gives the team's rooms new ones on their next use, without their
files.
Empty `OPENARITY_SANDBOX_IMAGE` means the lite image published with this
brain, `ghcr.io/laplacianai/openarity-sandbox:sha-<commit>`, or `:latest` when
the brain was built without knowing its commit; standard is the same tag with
`-standard` added, unless `OPENARITY_SANDBOX_IMAGE_STANDARD` names another. An
operator who mirrors the images sets both. E2B runs no image by name: the brain
builds the team's image into each E2B team's account as a template,
`openarity-sandbox-<commit>` or `openarity-sandbox-standard-<commit>`, when the
sandbox is saved or its first room starts, at 2 vCPUs and 2 GiB, unless the
team names a template of its own. The image build passes the commit as
`REVISION`.

## Secrets and object storage

Both pick an implementation by name. Nothing is inferred from which other
settings happen to be set — a typo fails at startup listing the valid values,
rather than falling back to a store that holds nothing and losing everything
quietly.

| Variable                           | Default                 | What it does                             |
| ---------------------------------- | ----------------------- | ---------------------------------------- |
| `OPENARITY_SECRETS_BACKEND`        | `static`                | `static`, `openbao`, `vault`             |
| `OPENARITY_SECRETS_ADDR`           | `http://localhost:8200` | Where the secret store listens           |
| `OPENARITY_SECRETS_APPROLE_ID`     | empty                   | AppRole id, required outside `static`    |
| `OPENARITY_SECRETS_APPROLE_SECRET` | empty                   | AppRole secret                           |
| `OPENARITY_SECRETS_KV_MOUNT`       | `secret`                | The KV v2 mount to read and write        |
| `OPENARITY_OBJECTS_BACKEND`        | `memory`                | `memory`, `filesystem`, `s3`, `seaweedfs` |
| `OPENARITY_OBJECTS_PATH`           | see below               | Where `filesystem` writes                |
| `OPENARITY_OBJECTS_ENDPOINT`       | empty                   | Required by `s3` and `seaweedfs`         |
| `OPENARITY_OBJECTS_REGION`         | `us-east-1`             | Sent by `s3`, ignored by most clones     |
| `OPENARITY_OBJECTS_BUCKET`         | `openarity`             | The one bucket the brain uses            |
| `OPENARITY_OBJECTS_ACCESS_KEY`     | empty                   | `s3` credential                          |
| `OPENARITY_OBJECTS_SECRET_KEY`     | empty                   | `s3` credential                          |

`OPENARITY_OBJECTS_PATH` defaults to `/var/lib/openarity/objects`.

`static` and `memory` hold their contents in the process and lose them on
restart. That is the point in development; outside it both are refused at
startup, because a brain that starts and silently loses every attachment is
worse than one that does not start.

`openbao` and `vault` name the same adapter today — OpenBao is the fork of the
last MPL-2.0 Vault, so the API and the KV v2 semantics are unchanged. They are
two names because the two are developed separately now, and what sits behind
one should be able to change without anybody editing their configuration.

`seaweedfs` is the S3 adapter under its own name, for the same reason:
SeaweedFS is reached through its S3 gateway today, and naming it means a
difference found later is a change behind the name, not to everyone's
configuration. It is what `make objects` starts for local development.

`s3` speaks the S3 API, which is a de-facto interface rather than a standard.
MinIO, Garage, Ceph, SeaweedFS, Cloudflare R2, Backblaze B2 and Google Cloud
Storage all serve it; only put, get, delete and multipart upload are used,
which is the part every implementation actually serves. A file over 8 MiB is
written as a multipart upload, aborted if the write fails; set the bucket to
abort incomplete multipart uploads after a day too, where the store has such a
lifecycle rule, for a brain stopped in the middle of one: its parts are stored
until something aborts them.

A webhook carrying a file writes here: the gateway fetches it, decides its type
from the bytes rather than from what the sender claimed, encrypts it under a
per-team AES-256-GCM key held in the secret store, and writes a row naming the
object. A file is sealed in 64 KiB chunks under a key of its own derived from
the team's, so one of any size is written and read without being held whole. The store never holds a key and never holds a plaintext, so reading one
team's attachments needs the bucket *and* that team's key.

Reading one back goes through the brain rather than through a URL to the
bucket, because the bucket holds ciphertext under a key it does not have. The
response carries the type recorded when the file arrived, under
`X-Content-Type-Options: nosniff` — never a type guessed from the filename.

`OPENARITY_DEV_TOKEN` is a single shared secret compared in constant time. It
exists so a development machine does not need an identity provider, and it has
no place in a deployment — use OIDC there. `OPENARITY_SUPER_ADMINS` lists token
subjects, not email addresses, and a super admin bypasses every team-scoped
check.
