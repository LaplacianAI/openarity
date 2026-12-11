# The room images: what a command MCP server, or an agent's workspace, runs in.
# Every sandbox provider starts its rooms from one, and the provider runs
# `sandbox shim -- <command>` or `sandbox workspace` itself, so there is no
# ENTRYPOINT here to hide the command.
#
# Two targets, a team's room image:
#   lite      Node, Python and uv. The default, and the last stage, so a build
#             that names no target gets it.
#   standard  lite, plus Chromium and the office tools that Anthropic's docx,
#             xlsx, pptx and pdf skills run, with those skills at
#             /opt/openarity/skills, and Go.
#
# Build context is the repository root, so this file can see apps/sandbox.
#
#   docker build -f deployment/sandbox/Dockerfile -t openarity/sandbox .
#   docker build -f deployment/sandbox/Dockerfile --target standard -t openarity/sandbox:standard .

# The repository's Go: it builds the shim, and the standard image carries it.
ARG GO_VERSION=1.27.5

# Pinned to the build machine, never the machine built for: see
# deployment/Dockerfile, which says why in full. Go cross-compiles natively.
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build

WORKDIR /src/apps/sandbox

ARG TARGETARCH
ARG TARGETOS

# GOWORK=off so the build uses apps/sandbox's own go.mod: the workspace at the
# repository root lists modules this image does not copy. CGO_ENABLED=0 makes
# the binary static, so it runs on any libc the room has, and cross-compiles.
ENV GOWORK=off CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH

# Dependencies first, so this layer survives most rebuilds.
COPY apps/sandbox/go.mod apps/sandbox/go.sum ./
RUN go mod download

COPY apps/sandbox/ ./
RUN go build -trimpath -ldflags="-s -w" -o /sandbox ./cmd/sandbox

# Stage names for what is copied out of other images (Node, uv and Go), so
# each version is pinned in one place. Node and Python are both Debian
# bookworm, so the node binary runs against the glibc of the Python base, and
# Go's bookworm build is the one for that glibc too.
FROM node:22.21.1-bookworm-slim AS node
FROM ghcr.io/astral-sh/uv:0.9.9 AS uv
FROM golang:${GO_VERSION}-bookworm AS go

# MCP servers are published as npm packages (npx) and Python packages (uvx);
# this is the smallest base that runs both. E2B needs a Debian, Ubuntu, Fedora,
# Arch or Alpine image with /etc/os-release, and bash for its login shell.
FROM python:3.12.12-slim-bookworm AS lite

COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
 && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx

COPY --from=uv /uv /uvx /usr/local/bin/
COPY --from=build /sandbox /usr/local/bin/sandbox

# What an agent's Bash reaches for first, beside node, npm, python and uv.
RUN apt-get update \
 && apt-get install -y --no-install-recommends git curl ca-certificates \
 && rm -rf /var/lib/apt/lists/*

# An agent's workspace. Providers run rooms as users of their own (sandboxd
# as 65534, which mounts a tmpfs here), so it is writable by any.
RUN mkdir -m 1777 /workspace

# A named user, not root. Its home is where npx and uvx keep their caches, so
# it has to be writable by it.
RUN useradd --uid 10001 --create-home --home-dir /home/sandbox --shell /bin/bash sandbox

USER sandbox
ENV HOME=/home/sandbox
WORKDIR /home/sandbox

# The standard image: lite, plus what a browser server and an agent's office
# work need. It is installed as root at build time because a room cannot
# install anything: it runs unprivileged, on a read-only root.
FROM lite AS standard

# Root's own home while root installs: with lite's HOME, uv and npm left their
# caches in the image user's home, owned by root, and that user could then
# write no cache of its own there, Go's among them.
USER root
ENV HOME=/root

# The office venv comes first on PATH, so `python` and `markitdown` are the
# ones the skills expect. Chromium is shared and read-only; a server whose
# Playwright wants another revision sets PLAYWRIGHT_BROWSERS_PATH to a path in
# its home in its own settings, and downloads it there.
ENV PATH=/opt/openarity/office/bin:$PATH \
    PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright

# LibreOffice without its GUI, poppler (pdftoppm, pdftotext, pdfimages), qpdf,
# pandoc and ImageMagick, which the skills call by name, and ffmpeg and
# Tesseract (English), as Anthropic's cloud sandbox has them. The fonts keep a
# document's layout: Carlito and Caladea have Calibri's and Cambria's metrics,
# Liberation has Arial's and Times New Roman's. libatomic1 is for the Node
# binary Python's Playwright runs as its driver, which needs it on arm64.
#
# LibreOffice comes from bookworm-backports (25.2): bookworm's own 7.4 aborts
# running the macro the xlsx skill's recalc.py recalculates a workbook with,
# headless (found by smoke.sh).
RUN echo "deb https://deb.debian.org/debian bookworm-backports main" \
      > /etc/apt/sources.list.d/bookworm-backports.list \
 && apt-get update \
 && apt-get install -y --no-install-recommends -t bookworm-backports \
      libreoffice-writer-nogui libreoffice-calc-nogui libreoffice-impress-nogui \
 && apt-get install -y --no-install-recommends \
      poppler-utils qpdf pandoc imagemagick ffmpeg tesseract-ocr tesseract-ocr-eng \
      libatomic1 \
      fonts-liberation2 fonts-dejavu-core fonts-noto-core \
      fonts-crosextra-carlito fonts-crosextra-caladea \
 && rm -rf /var/lib/apt/lists/*

# What the skills say is preinstalled, and what their scripts import: locked
# with hashes in standard/requirements.txt.
COPY deployment/sandbox/standard/requirements.txt /opt/openarity/requirements.txt
# Compiled here: the root is read-only, so a room could not write them, and
# would compile every import again on each start. A wheel as large as
# Playwright's outlasts uv's default 30 s on a slow link.
RUN uv venv --python /usr/local/bin/python3.12 /opt/openarity/office \
 && VIRTUAL_ENV=/opt/openarity/office UV_HTTP_TIMEOUT=300 uv pip install --no-cache --require-hashes \
      --compile-bytecode -r /opt/openarity/requirements.txt

# The Node packages the skills require, linked at /node_modules: Node looks
# for a package in every parent of a script's directory, ending at /, so
# require() and import both find them from any directory, as the skills expect.
# Every Node process in the room resolves them, an npx server's too, after its
# own node_modules. Install scripts run: sharp and Playwright need theirs.
COPY deployment/sandbox/standard/package.json deployment/sandbox/standard/package-lock.json /opt/openarity/node/
RUN cd /opt/openarity/node \
 && npm ci --omit=dev --no-audit --no-fund \
 && npm cache clean --force \
 && ln -s /opt/openarity/node/node_modules /node_modules

# Chromium and its system libraries, from the Node package's Playwright
# (1.65.1). The Python package is 1.65.2, which wants the same Chromium
# (revision 1255), so either launches it.
RUN /opt/openarity/node/node_modules/.bin/playwright install --with-deps chromium \
 && rm -rf /var/lib/apt/lists/* /tmp/*

# Go, without gcc: cgo is off when no C compiler is found, so a build is pure
# Go, and -race, which needs cgo, is not available. `go` on PATH is a wrapper:
# a room's /tmp on sandboxd is 64 MiB, which a compile outgrows, and noexec,
# where `go test` and `go run` could not run what they build, so it points
# GOTMPDIR into the home, which every provider makes writable. The caches are
# the home's too, by Go's defaults.
COPY --from=go /usr/local/go /usr/local/go
COPY deployment/sandbox/standard/go /usr/local/bin/go
RUN ln -s /usr/local/go/bin/gofmt /usr/local/bin/gofmt
# As the golang image sets it, and copying its files does not: a module that
# asks for a newer Go is refused, not met with a download into a room's home.
ENV GOTOOLCHAIN=local

COPY deployment/sandbox/skills/ /opt/openarity/skills/
COPY deployment/sandbox/standard/smoke.sh /opt/openarity/smoke.sh

USER sandbox
ENV HOME=/home/sandbox

# A missing library fails this build, not an agent's run. Its own home, so
# what LibreOffice, fontconfig and Matplotlib cache there stays out of the
# image: a room starts with an empty home on every provider.
ARG GO_VERSION
RUN HOME=/tmp/smoke-home GO_VERSION=$GO_VERSION /opt/openarity/smoke.sh /tmp/smoke && rm -rf /tmp/smoke /tmp/smoke-home

# The last stage is what a build without --target gets: lite, as before.
FROM lite
