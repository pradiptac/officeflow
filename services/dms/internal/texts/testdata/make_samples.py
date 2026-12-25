"""Small sample files for the contract test of the reader."""
import io, sys
from email.message import EmailMessage
from PIL import Image, ImageDraw, ImageFont
from reportlab.pdfgen import canvas
from pypdf import PdfReader, PdfWriter
import docx, openpyxl, pptx
out = sys.argv[1] + "/"
FONT = "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"
def scan(lines):
    im = Image.new("L", (1240, 600), 255); d = ImageDraw.Draw(im); f = ImageFont.truetype(FONT, 40)
    for i, l in enumerate(lines): d.text((80, 80 + 90 * i), l, font=f, fill=0)
    return im.convert("1")
def pdf(name, text, **kw):
    c = canvas.Canvas(out + name, invariant=1); c.drawString(72, 760, text); c.showPage(); c.save()
pdf("text.pdf", "The marmalade contract ends in October.")
im = scan(["Invoice for seventeen lanterns", "Rechnung über siebzehn Straßenlaternen"])
im.convert("1").save(out + "scan.tif", compression="group4")
im.save(out + "scan.pdf", resolution=150)
w = PdfWriter(clone_from=out + "text.pdf"); w.encrypt("secret-word", algorithm="AES-256"); w.write(out + "locked.pdf")
d = docx.Document(); d.add_heading("Minutes"); d.add_paragraph("The harpsichord was tuned."); t = d.add_table(1, 2); t.cell(0, 0).text = "Left"; t.cell(0, 1).text = "Right"
p = io.BytesIO(); im.save(p, "PNG"); d.add_picture(p); d.save(out + "text.docx")
b = openpyxl.Workbook(); b.active.append(["Article", "Pieces"]); b.active.append(["Tambourine", 42]); b.save(out + "text.xlsx")
m = EmailMessage(); m["Subject"] = "Delivery of the gramophone"; m["From"] = "Ann <ann@example.com>"; m["To"] = "bob@example.com"
m.set_content("Dear Bob,\nthe gramophone arrives on Monday.\n"); m.add_attachment(open(out + "text.pdf", "rb").read(), maintype="application", subtype="pdf", filename="contract.pdf")
open(out + "text.eml", "wb").write(bytes(m))
open(out + "text.txt", "w", encoding="utf-8").write("A plain note about the zeppelin.\nGrüße aus Köln\n")
open(out + "latin1.txt", "w", encoding="latin-1").write("Schöne Grüße aus Köln, die Lieferung verzögert sich natürlich.\n")
data = open(out + "text.pdf", "rb").read(); open(out + "broken.pdf", "wb").write(data[:200] + b"\0garbage" * 50)
