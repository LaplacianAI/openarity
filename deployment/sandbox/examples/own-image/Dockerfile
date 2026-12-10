# A team's own room image: one of Openarity's with the programs its skills
# call added. Any tool that comes as skills plus a program runs this way;
# the three installs below show where each kind of program goes, and are
# examples to replace with your tool's own.
#
# Build it FROM the sandbox image of the brain you run: the same tag as the
# brain's image (sha-<commit>, or latest), with -standard added to start from
# standard. Rebuild it, under a new tag, when the brain is upgraded; a brain
# refuses a room whose image is older than it, and its message names the tag.
ARG BASE=ghcr.io/laplacianai/openarity-sandbox:latest
FROM ${BASE}

# A room runs unprivileged on a read-only root, so everything is installed
# here, at build time, as root.
USER root

# 1. System packages, from Debian. Here: Graphviz, for `dot`.
RUN apt-get update \
 && apt-get install -y --no-install-recommends graphviz \
 && rm -rf /var/lib/apt/lists/*

# 2. A Python program, in a venv of its own, put on PATH. Here: qrcode.
#    Pin versions, so a rebuild is the image you tested.
RUN uv venv /opt/tools \
 && uv pip install --python /opt/tools/bin/python --no-cache "qrcode[pil]==8.2"
ENV PATH="/opt/tools/bin:${PATH}"

# 3. A Node program, installed globally, which puts it on PATH. Here: svgo.
RUN npm install --global --no-fund --no-audit svgo@4.0.0 \
 && npm cache clean --force

# Back to the image's own user. Keep no ENTRYPOINT or CMD: the brain runs the
# room's command itself, through the `sandbox` binary the base image holds.
USER sandbox
