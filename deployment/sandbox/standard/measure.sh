#!/usr/bin/env bash
# Measures what a room image needs: each load runs in a room of its own, made
# as sandboxd makes one (rooms.Harden: read-only root, user 65534, tmpfs /tmp
# and home, every capability dropped, no new privileges, 256 pids, swap equal
# to memory, /workspace on a volume of its own), and the room's peak memory
# and the load's time are printed. The images' minimums, and the presets
# around them, are set from these numbers.
#
#   measure.sh <image> [memory, default 4g] [cpus, default 2]
#
# A load that does not fit the memory is killed, and says so.
set -euo pipefail

image="${1:?an image, such as openarity/sandbox:standard}"
memory="${2:-4g}"
cpus="${3:-2}"

room() {
  docker run --rm --network none \
    --read-only --user 65534:65534 --cap-drop ALL --security-opt no-new-privileges \
    --pids-limit 256 --memory "$memory" --memory-swap "$memory" --cpus "$cpus" \
    --tmpfs /tmp:rw,noexec,nosuid,nodev,size=64m \
    --tmpfs /home/sandbox:rw,exec,nosuid,nodev,size=512m,uid=65534,gid=65534,mode=0700 \
    -v /workspace \
    -e HOME=/home/sandbox -w /workspace "$image" bash -ec "$1"'
echo "peak_bytes $(cat /sys/fs/cgroup/memory.peak 2>/dev/null || echo unknown)"'
}

measure() {
  local name="$1" script="$2" start end out
  start=$(date +%s)
  local peak mib
  if out=$(room "$script" 2>&1); then
    end=$(date +%s)
    peak=$(sed -n 's/^peak_bytes //p' <<<"$out")
    # A daemon without cgroup v2's memory.peak says unknown, not 0.
    if [[ "$peak" =~ ^[0-9]+$ ]]; then mib="$(( peak / 1048576 ))"; else mib="n/a"; fi
    printf '%-10s %6s MiB  %4ss\n' "$name" "$mib" "$(( end - start ))"
  else
    printf '%-10s failed at %s (exit %s)\n%s\n' "$name" "$memory" "$?" "$(tail -5 <<<"$out")"
  fi
}

echo "image $image, rooms of $memory and $cpus CPUs"

measure idle 'true'

measure smoke '/opt/openarity/smoke.sh /workspace/smoke >/dev/null'

# A cold Chromium start, and a page with a thousand styled rows laid out.
measure browser 'python - <<PY
from playwright.sync_api import sync_playwright
rows = "".join(f"<tr><td>{i}</td><td style=\"color:#{i%999:03d}\">row {i}</td></tr>" for i in range(1000))
with sync_playwright() as p:
    b = p.chromium.launch()
    page = b.new_page()
    page.set_content(f"<table>{rows}</table>")
    page.screenshot(path="page.png", full_page=True)
    b.close()
PY'

# Twenty slides with a picture each, rendered to PDF and then to images.
measure pptx 'cat > deck.js <<JS
const pptxgen = require("pptxgenjs");
const sharp = require("sharp");
(async () => {
  const png = await sharp({ create: { width: 800, height: 450, channels: 3, background: "#2A6F97" } }).png().toBuffer();
  const pres = new pptxgen();
  for (let i = 1; i <= 20; i++) {
    const s = pres.addSlide();
    s.addText("Slide " + i, { x: 0.5, y: 0.3, w: 9, h: 0.8, fontSize: 32 });
    s.addImage({ data: "image/png;base64," + png.toString("base64"), x: 1, y: 1.3, w: 8, h: 4 });
  }
  await pres.writeFile({ fileName: "deck.pptx" });
})();
JS
node deck.js
cd /opt/openarity/skills/pptx && python scripts/office/soffice.py --headless --convert-to pdf --outdir /workspace /workspace/deck.pptx >/dev/null
pdftoppm -png -r 80 /workspace/deck.pdf /workspace/slide'

# Ten thousand rows of formulas, recalculated by LibreOffice.
measure xlsx 'python - <<PY
from openpyxl import Workbook
wb = Workbook(); ws = wb.active
for i in range(1, 10001):
    ws.cell(row=i, column=1, value=i)
    ws.cell(row=i, column=2, value=f"=A{i}*2")
    ws.cell(row=i, column=3, value=f"=SUM(B1:B{i})")
wb.save("big.xlsx")
PY
cd /opt/openarity/skills/xlsx && out=$(python scripts/recalc.py /workspace/big.xlsx 120) && grep -qF "\"success\"" <<<"$out"'

# Fifty pages of text: written, read back page by page, drawn as images.
measure pdf 'python - <<PY
from reportlab.lib.pagesizes import letter
from reportlab.pdfgen import canvas
import pdfplumber
c = canvas.Canvas("long.pdf", pagesize=letter)
for page in range(50):
    for line in range(50):
        c.drawString(72, 740 - line * 13, f"Page {page + 1}, line {line + 1}: the quick brown fox jumps over the lazy dog.")
    c.showPage()
c.save()
with pdfplumber.open("long.pdf") as pdf:
    assert sum(len(p.extract_text()) for p in pdf.pages) > 100000
PY
pdftoppm -png -r 72 long.pdf page'

# Go's own command built from the image's source, cold: a large compile that
# needs no network, with its build cache in the home, which is charged to the
# room's memory. Then one standard-library package's tests, run from GOTMPDIR.
measure go 'go build -o /workspace/go-built cmd/go && /workspace/go-built version >/dev/null
go test -count=1 strings >/dev/null'
