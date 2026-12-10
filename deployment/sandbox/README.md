# The room images

A command MCP server (one started with `npx`, `uvx` or any other command) runs
in a room: a sandbox the brain makes for it. An agent's workspace is a room
too. Every sandbox provider starts its rooms from one of two images, built
from the one Dockerfile as targets:

- **lite**, the default: the `sandbox` binary (the shim), Node 22 with npm and
  npx, Python 3.12 with `uv` and `uvx`, git, curl and a non-root user.
- **standard**: lite, plus a browser, office tools and Go. See
  [The standard image](#the-standard-image).

Neither has an entrypoint. The brain runs `sandbox shim --listen :8080 --
<command>` or `sandbox workspace` itself.

```sh
# from the repository root
docker build -f deployment/sandbox/Dockerfile -t openarity/sandbox .
docker build -f deployment/sandbox/Dockerfile --target standard -t openarity/sandbox:standard .
```

CI publishes both beside the brain's image, in the same workflow
(`.github/workflows/publish-image.yml`), for every commit of `main` that has a
brain image, to one repository:

- lite: `ghcr.io/laplacianai/openarity-sandbox:latest` and `:sha-<commit>`
- standard: `:latest-standard` and `:sha-<commit>-standard`

A brain starts rooms from the sandbox image of its own commit. One repository,
with the image as a tag suffix, is what lets sandboxd's default
`SANDBOXD_IMAGES` allow both. Each team chooses lite or standard in its
settings, or an image of its own built FROM one of these:
[examples/own-image](examples/own-image/README.md) shows how, and checks one.

## The standard image

What a server that drives a browser, or an agent making documents or working
on Go, needs, installed as root when the image is built: a room cannot install
anything, since it runs unprivileged on a read-only root.

- **A browser.** Chromium and its system libraries, from Playwright
  1.65.1, at `/opt/ms-playwright` (`PLAYWRIGHT_BROWSERS_PATH`). The Node
  package is 1.65.1 and the Python one 1.65.2; both use that Chromium
  (revision 1255), so either launches it. A
  server that brings a Playwright of another release, or Patchright, needs its
  own revision: give it `PLAYWRIGHT_BROWSERS_PATH=/home/sandbox/.cache/ms-playwright`
  and `TMPDIR=/home/sandbox` in its settings, and it downloads one into its
  home, which then has to fit that room's size (see What it needs below).
- **Office tools.** LibreOffice 25 (Writer, Calc and Impress, without
  their GUI, from bookworm-backports; 25.2 when this was written), poppler (`pdftoppm`, `pdftotext`,
  `pdfimages`), `qpdf`, `pandoc`, ImageMagick, `ffmpeg` and Tesseract with
  English, with fonts that keep a document's layout: Liberation, DejaVu,
  Noto, and Carlito and Caladea, which have Calibri's and Cambria's metrics.
- **Python libraries,** in a venv at `/opt/openarity/office`, first on `PATH`:
  `openpyxl`, `pandas`, `markitdown`, `python-pptx`, `pypdf`, `pdfplumber`,
  `pdf2image`, `pytesseract`, `reportlab`, `python-docx`, NumPy, Matplotlib,
  `lxml`, `defusedxml`, Pillow and Playwright,
  locked with hashes in `standard/requirements.txt`. The venv is read-only, as
  the root is.
- **Node packages,** locked in `standard/package-lock.json` and linked at
  `/node_modules`, so `require('docx')` and `import ... from 'pdf-lib'` work
  from any directory: `docx`, `pptxgenjs`, `pdf-lib`, `pdfjs-dist`, `jszip`,
  `react`, `react-dom`, `react-icons`, `sharp` and Playwright. Every Node
  process in a room resolves them, an `npx` server's too, after its own
  `node_modules`.
- **Anthropic's `docx`, `xlsx`, `pptx` and `pdf` skills,** at
  `/opt/openarity/skills/<name>`, each with its `LICENSE.txt` (Apache 2.0).
  Each skill runs its scripts from its own directory. `skills/` holds them
  unchanged, at the commit in `skills/UPSTREAM`; `vendor-skills` copies them
  again, at that commit or another one. The same run writes the brain's
  built-in copy, `apps/brain/internal/skill/builtin/`: the skills' text without
  their scripts, with a preface pointing at this directory, so a team that
  adds `builtin:<name>` reads the version whose scripts its room runs.

  One tool the pdf skill mentions is left out: `pdftk`, which it uses only if
  available and which needs Java.
- **Go,** the repository's own release (`GO_VERSION` in the Dockerfile, which
  also builds the shim), from the `golang` image's bookworm build, at
  `/usr/local/go` (about 280 MB of the image), with `go` and `gofmt` on
  `PATH`. There is no C compiler, so Go turns cgo off: builds are pure Go, and
  `-race`, which needs cgo, is not available. `GOTOOLCHAIN=local`, as in the
  `golang` image: a module that asks for a newer Go is refused rather than met
  with a toolchain download; a room that wants the download sets
  `GOTOOLCHAIN=auto`.

  `go` on `PATH` is a short wrapper (`standard/go`) that sets `GOTMPDIR` to
  `go-tmp` in the user's cache directory (`$XDG_CACHE_HOME`, or
  `$HOME/.cache`) when a room has not set one. On sandboxd a room's `/tmp` is
  64 MiB, which a compile outgrows (`go vet` of a small module ran out of it),
  and `noexec`, where `go test` and `go run` could not execute what they
  build. If that directory cannot be made, the wrapper says so and Go runs as
  it would without it.

  Go's work directory (by the wrapper), module cache and build cache (by Go's
  defaults) are all in the home, and on sandboxd the home is charged to the
  room's memory.
  Modules are downloaded when a build needs them, so a room needs the network
  for any module beyond the standard library; on E2B, the team's egress rules
  have to allow `proxy.golang.org:443` and `sum.golang.org:443`. `go install`
  puts binaries in `$HOME/go/bin`, which is not on `PATH`.

The document side follows Anthropic's own cloud sandbox
([its reference](https://platform.claude.com/docs/en/managed-agents/cloud-sandboxes-reference)):
the same tools and Python libraries, and Playwright for Python and Node with
one Chromium at `PLAYWRIGHT_BROWSERS_PATH`. Its TeX Live, other languages and
databases are not here: they are a heavier image's, which a team can choose
when one exists.

**Checked when built.** `standard/smoke.sh` runs at the end of the build, as
the image's own user on a writable root. It makes a docx, an xlsx, a pptx and
a fillable PDF the way each skill makes one, and runs the skill's main scripts
on each: the validators, `recalc.py`, the LibreOffice render, the form extract
and fill. It reads a scanned page by OCR, opens a page in Chromium from Python
and from Node, vets, tests, builds and runs a Go module, and checks the rest
by name: poppler's tools, ImageMagick, the fonts, LibreOffice 25, and the Node
and Python packages. A missing library fails the build, not an agent's run.
Not every helper script of every skill is run.

**What it is built from.** The Python and Node packages are locked with
hashes, and the base images by tag. Debian's packages, LibreOffice among
them, are what the archive has on the day of the build; the smoke test is
what keeps a change there from shipping unnoticed.

**What it needs.** `standard/measure.sh <image> [memory] [cpus]` runs each
load in a room of its own, made as sandboxd makes one, and prints the room's
peak memory and the time. Measured on arm64, 2026-11-29; the Go load and the
smoke test, which has run Go since, on 2026-12-03:

| Load | Peak memory | 4 GiB, 2 CPUs | 768 MiB, 1 CPU | 768 MiB, 0.5 CPU |
|---|---|---|---|---|
| A cold Chromium, a 1,000-row page laid out and captured | 552 MiB | 4 s | 9 s | 9 s |
| 20 slides with a picture each, to PDF, to images | 171 MiB | 5 s | 6 s | 5 s |
| 10,000 rows of formulas recalculated by LibreOffice | 175 MiB | 5 s | 11 s | 9 s |
| 50 pages of PDF written, read back, drawn | 334 MiB | 10 s | 23 s | 14 s |
| Go's own `cmd/go` built cold, then a package's tests | 573 MiB | 33 s | 62 s | 228 s |
| The whole smoke test | 533 MiB | 34 s | 54 s | 188 s |

Peak memory is the highest of its runs. Every load fits today's server room,
768 MiB and half a CPU. The browser and Go are the largest, and a real site's
page is heavier than this one. Go's build cache lives in the home, which is
charged to memory on sandboxd: building a project with many modules adds their
downloads and its cache to that, so such work needs a larger room. A compile
at half a CPU is slow, and the time is mostly the CPU's. The other loads'
times vary from run to run by more than the CPU limit moves them, so read them
as a rough guide.

**A server that brings its own browser** is the expensive case. Patchright
1.64.4, which a LinkedIn server runs, wants Chromium 1248, not the image's
1255, so its `patchright install chromium` downloads one. In a room with
`PLAYWRIGHT_BROWSERS_PATH` and `TMPDIR` both in its home, the install takes
50 s, the home grows to 822 MB, and the room peaks at 1,193 MiB, since the
home is a tmpfs charged to memory. `TMPDIR` matters: the download is written
to `/tmp` first, and a room's 64 MiB `/tmp` is out of space before it ends.
Such a server needs a room sized for it.

## Updating the pins

From `deployment/sandbox/standard`, after editing `requirements.in` or
`package.json`:

```sh
uv pip compile requirements.in --universal --python-version 3.12 --generate-hashes -o requirements.txt
npm install --package-lock-only --ignore-scripts --no-audit --no-fund
```

Python's and Node's Playwright must use the same Chromium revision (each
lists it in its `browsers.json`), or the smoke test fails on the one whose
browser is missing. `../vendor-skills <commit>` moves the skills.

Both `package.json` files hold an `overrides` entry for a dependency whose
range in its parent still allows a vulnerable release: `image-size` here,
which `pptxgenjs` lists but never loads, and `tar` in `e2b/`, which `e2b`
loads only to upload a template's local files, which ours does not copy.
Keep each until its parent's own range excludes the vulnerable releases, then
drop it and regenerate the lockfile.

## Which image a room starts from

The brain's choice, never a team's: a team picks a provider, its address and
its key, and nothing else.

- **sandboxd** pulls the image itself the first time a room needs it, and only
  an image under its `SANDBOXD_IMAGES` prefixes.
- **Daytona** is sent the image reference and builds and caches it itself.
- **E2B** does not run an image by name; it runs a template built in the
  team's own E2B account. The brain builds the room image there itself, as
  `openarity-sandbox-<commit>` at 2 vCPUs and 2 GiB, when the team saves E2B
  in Settings or its first room starts; Settings shows the build, and until it
  is ready agents are told to try again in a few minutes. An upgrade builds the
  new release's template the same way.

  A team may instead name a template of its own, in Settings or with `oa teams
  settings set --e2b-template`, and the brain then builds nothing. `e2b/`
  builds one by hand:

  ```sh
  cd deployment/sandbox/e2b
  npm ci
  E2B_API_KEY=e2b_... npm run build
  ```

  - `SANDBOX_IMAGE` builds from another tag, for example
    `ghcr.io/laplacianai/openarity-sandbox:sha-<commit>`. The default is `latest`.
  - `TEMPLATE_NAME` names the template; the default is `openarity-sandbox`.
  - Another team's public template is named `owner/name`
    ([public templates](https://e2b.dev/docs/faq/public-templates)).
  - Build again for a newer image: a template is a snapshot.

E2B sandboxes cannot reach the internet unless the team's egress rules allow
it, and `npx` has to fetch its package: the rules must include the npm registry
(`registry.npmjs.org:443`), and whatever the server itself talks to.
