# A team's own room image

A tool that comes as skills plus a program (a renderer, a converter, a
graph builder, a voice) runs in Openarity when its program is in the team's
rooms. Its skills tell the agent which commands to run; the agent runs them in
its workspace, and its files reach the person through `keep_file` and
`send_file`, on any channel.

## Which path a tool takes

1. **Its programs are already in a room image.** Lite has Node, Python, `uv`,
   git and curl; standard adds a browser, LibreOffice, poppler, pandoc,
   ImageMagick, `ffmpeg`, Tesseract and Go (see
   [the room images](../../README.md)).
   Import the tool's skills, choose that image, and it works.
2. **Its programs install in a few seconds.** A skill may tell the agent to
   `uvx` or `npx` them. That works on any image, but every new room downloads
   them again.
3. **Its programs are heavy, or need system packages.** Build an own image:
   one of Openarity's with the programs added. The team's rooms start from it
   instead.

A heavy program may move to an own image even when path 2 works, to skip the
install in every new room.

## Build one

[`Dockerfile`](Dockerfile) is a starting point. It adds a Debian package, a
Python program in a venv and a Node program, the three places a program goes.
Replace them with your tool's, pinned to versions:

```sh
docker build --platform linux/amd64 \
  --build-arg BASE=ghcr.io/laplacianai/openarity-sandbox:sha-<commit> \
  -t ghcr.io/acme/room:1 deployment/sandbox/examples/own-image
docker push ghcr.io/acme/room:1
```

**`BASE` is the sandbox image of the brain you run:** the same tag as the
brain's image, `sha-<commit>`. Add `-standard` to start from standard.
`--platform linux/amd64` builds what the providers run, even on an ARM
machine.

Install as root, as the example does. A room runs unprivileged on a read-only
root, so nothing can be installed later. Do not count on the image's `sandbox`
user: sandboxd runs a room as 65534, and other providers may pick a user of
their own. So leave what you install readable and runnable by any user, and
nothing in `/home/sandbox`. Leave out `ENTRYPOINT` and `CMD`: the brain starts
the room's command itself.

Then save it. A team admin (the `team:settings` permission) opens Settings →
Tools → Sandbox, chooses **Own** under Room image, and names the reference.
From a terminal:

```sh
oa teams settings set <team> --own-image ghcr.io/acme/room:1
oa teams settings show <team>     # room image own, and the reference
```

Saving a new reference gives each of the team's rooms a new one, without the
files in its old one. Choosing lite or standard again clears the reference.

## When the brain is upgraded

Every room says which version of the room contract it speaks, the way the
brain talks to the `sandbox` program inside it. A brain asks an own image's
room before using it. If the room is older than the brain, the brain refuses
it and runs nothing. The agent tells the person why, and which image to
rebuild from.

So after an upgrade that raises the contract, rebuild the image FROM the new
brain's sandbox image, push it under a **new** tag or digest, and save that
reference. Saving the same reference again keeps the room it has. A refused
workspace keeps its files until the team's keep hours pass.

Most upgrades do not raise the contract, and an image built from an earlier
tag keeps working. Rebuilding on every upgrade is the simple rule.

## Where the image may come from

- **sandboxd** runs only images under `SANDBOXD_IMAGES`, which by default is
  Openarity's repository alone. Its operator adds the team's repository
  (`ghcr.io/acme/room`, with no tag) before own images run there. It pulls
  the image when a room first needs it, and removes it once no room names it
  and it has gone a day unused (sooner after sandboxd restarts), so push it
  to a registry: an image that exists only on sandboxd's daemon cannot be
  pulled back.
- **Daytona** pulls the reference into the team's account, from any registry
  it can reach.
- **E2B** builds the reference into the team's account as a template,
  `openarity-sandbox-own-<hash12>`, with the workspace size added when the
  team sets one. A team on an E2B template of its own already has an own
  image, and cannot name one here as well.

A private registry needs the provider's own login to it. The brain holds no
registry credentials. A reference without a tag is a moving `latest`, and a
tag can be pushed again; only a digest (`@sha256:…`) is exactly what you
tested.

## Check it

[`smoke.sh`](smoke.sh) builds the example and starts its room as sandboxd
does: as user 65534, with no capabilities, on a read-only root with a noexec
`/tmp`. It checks what the brain checks, that the room's health check says a
room contract at least the brain's, and that the example's programs run in
the room:

```sh
# FROM this checkout's lite image, or FROM a published one:
deployment/sandbox/examples/own-image/smoke.sh
deployment/sandbox/examples/own-image/smoke.sh <base image>
```

For your own image, replace the commands in the script's last `docker exec`,
which run the example's three programs, with your programs' own. CI runs it
FROM the lite image of every change to the room images.
