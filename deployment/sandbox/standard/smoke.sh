#!/usr/bin/env bash
# The standard room image's smoke test: each vendored skill's scripts run on a
# file made the way the skill makes one, with the libraries it says are
# preinstalled, and the browser opens a page. The image build runs it as the
# room's user, so a missing library fails the build, not an agent's run.
# measure.sh runs it again under a room's limits.
#
#   smoke.sh [work directory]    # default: a new one under $TMPDIR
set -euo pipefail

skills=/opt/openarity/skills
work="${1:-$(mktemp -d)}"
mkdir -p "$work"
cd "$work"
ok() { printf 'ok   %s\n' "$1"; }

# docx: docx-js from any directory, then the skill's validator, then text.
cat > make.js <<'JS'
const fs = require("fs");
const { Document, Packer, Paragraph, HeadingLevel, TextRun } = require("docx");
const doc = new Document({ sections: [{ children: [
  new Paragraph({ heading: HeadingLevel.HEADING_1, children: [new TextRun("Room smoke test")] }),
  new Paragraph({ children: [new TextRun("A paragraph the validator reads.")] }),
] }] });
Packer.toBuffer(doc).then((b) => fs.writeFileSync("smoke.docx", b));
JS
node make.js
(cd "$skills/docx" && python scripts/office/validate.py "$work/smoke.docx" >/dev/null)
markitdown smoke.docx | grep -q "Room smoke test"
ok "docx: docx-js, validate.py, markitdown"

# xlsx: openpyxl writes formulas, the skill's recalc.py has LibreOffice
# compute them, and reports no errors.
python - <<'PY'
from openpyxl import Workbook
wb = Workbook()
ws = wb.active
for i in range(1, 11):
    ws.cell(row=i, column=1, value=i)
ws["B1"] = "=SUM(A1:A10)"
ws["B2"] = "=B1/A1"
wb.save("smoke.xlsx")
PY
(cd "$skills/xlsx" && python scripts/recalc.py "$work/smoke.xlsx" 60) > recalc.json
python - <<'PY'
import json
from openpyxl import load_workbook
r = json.load(open("recalc.json"))
assert r.get("status") == "success", r
assert load_workbook("smoke.xlsx", data_only=True).active["B1"].value == 55, "B1 was not computed"
PY
ok "xlsx: openpyxl, recalc.py through LibreOffice"

# pptx: pptxgenjs with an icon rendered through react-icons and sharp, the
# skill's validator, then rendered to images through LibreOffice and poppler.
cat > deck.js <<'JS'
const pptxgen = require("pptxgenjs");
const React = require("react");
const { renderToStaticMarkup } = require("react-dom/server");
const { FaCheck } = require("react-icons/fa");
const sharp = require("sharp");
(async () => {
  const svg = renderToStaticMarkup(React.createElement(FaCheck, { size: 256, color: "#1F6F43" }));
  const png = await sharp(Buffer.from(svg)).png().toBuffer();
  const pres = new pptxgen();
  pres.layout = "LAYOUT_16x9";
  for (const title of ["One", "Two"]) {
    const s = pres.addSlide();
    s.addText(title, { x: 0.5, y: 0.5, w: 9, h: 1, fontSize: 36 });
    s.addImage({ data: "image/png;base64," + png.toString("base64"), x: 4, y: 2, w: 1.5, h: 1.5 });
  }
  await pres.writeFile({ fileName: "smoke.pptx" });
})();
JS
node deck.js
(cd "$skills/pptx" && python scripts/office/validate.py "$work/smoke.pptx" >/dev/null)
(cd "$skills/pptx" && python scripts/office/soffice.py --headless --convert-to pdf --outdir "$work" "$work/smoke.pptx" >/dev/null)
pdftoppm -png -r 50 smoke.pdf slide
[ -s slide-1.png ] && [ -s slide-2.png ]
(cd "$skills/pptx" && python scripts/slide_text.py "$work/smoke.pptx") | grep -q "Two"
ok "pptx: pptxgenjs, react-icons, sharp, validate.py, LibreOffice, pdftoppm"

# pdf: a fillable form made with reportlab, read and filled with the skill's
# scripts, its text read back with pdfplumber, its pages drawn with pdf2image.
python - <<'PY'
from reportlab.lib.pagesizes import letter
from reportlab.pdfgen import canvas
c = canvas.Canvas("form.pdf", pagesize=letter)
c.drawString(72, 720, "Name")
c.acroForm.textfield(name="name", x=120, y=705, width=200, height=20)
c.save()
PY
(cd "$skills/pdf" && python scripts/extract_form_field_info.py "$work/form.pdf" "$work/fields.json" >/dev/null)
grep -q '"name"' fields.json
echo '[{"field_id": "name", "page": 1, "value": "Ada"}]' > values.json
(cd "$skills/pdf" && python scripts/fill_fillable_fields.py "$work/form.pdf" "$work/values.json" "$work/filled.pdf" >/dev/null)
python - <<'PY'
import pdfplumber
from pdf2image import convert_from_path
from pypdf import PdfReader
assert PdfReader("filled.pdf").get_fields()["name"]["/V"] == "Ada"
assert "Name" in pdfplumber.open("filled.pdf").pages[0].extract_text()
assert convert_from_path("filled.pdf", dpi=30)
PY
qpdf --check filled.pdf >/dev/null
# A scanned page read back by OCR, as the pdf skill does with pytesseract.
pdftoppm -png -r 150 -singlefile filled.pdf scan
python -c 'import pytesseract; from PIL import Image; assert "Name" in pytesseract.image_to_string(Image.open("scan.png"))'
cat > pdf.mjs <<'JS'
import { readFileSync } from "fs";
import { PDFDocument } from "pdf-lib";
const doc = await PDFDocument.load(readFileSync("filled.pdf"));
if (doc.getPageCount() !== 1) throw new Error("pdf-lib read no page");
JS
node pdf.mjs
ok "pdf: reportlab, extract_form_field_info.py, fill_fillable_fields.py, pdfplumber, pdf2image, qpdf, Tesseract, pdf-lib"

# The browser: the image's Chromium, from Python and from Node.
python - <<'PY'
from playwright.sync_api import sync_playwright
with sync_playwright() as p:
    b = p.chromium.launch()
    page = b.new_page()
    page.set_content("<title>room</title><h1>ok</h1>")
    assert page.title() == "room"
    b.close()
PY
node -e '
const { chromium } = require("playwright");
(async () => {
  const b = await chromium.launch();
  const p = await b.newPage();
  await p.setContent("<title>room</title>");
  if ((await p.title()) !== "room") process.exit(1);
  await b.close();
})();'
ok "browser: Chromium from Python and Node Playwright"

# pandoc, for the docx skill's reading of a document as text.
pandoc smoke.docx -t plain | grep -q "Room smoke test"
ok "pandoc"

# The rest of the document libraries, and ffmpeg.
python - <<'PY'
import docx, matplotlib, numpy
matplotlib.use("Agg")
import matplotlib.pyplot as plt
plt.plot(numpy.arange(10)); plt.savefig("chart.png")
d = docx.Document(); d.add_picture("chart.png"); d.save("chart.docx")
PY
ffmpeg -loglevel error -f lavfi -i testsrc=duration=1:size=64x64:rate=5 clip.mp4
[ -s clip.mp4 ]
ok "python-docx, Matplotlib, NumPy, ffmpeg"
