"""A real Word file with a picture and a table. Needs MarkItDown and
python-docx, which the DocReader image has."""
import io
import json

import pytest


def test_word_file_with_a_picture_and_a_table(server):
    docx = pytest.importorskip("docx")
    pytest.importorskip("markitdown")
    image = pytest.importorskip("PIL.Image")
    from test_excel_parser import _load_excel_parser  # loads the real parsers package
    _load_excel_parser()
    import importlib
    parser = importlib.import_module("real_parsers.docx_parser").DocxParser()

    picture = io.BytesIO()
    image.effect_noise((240, 160), 90).save(picture, "PNG")
    picture.seek(0)
    doc = docx.Document()
    doc.add_heading("Topology", 1)
    doc.add_picture(picture)
    doc.add_paragraph("Switch A must stay on UPS power.")
    table = doc.add_table(rows=1, cols=2)
    table.rows[0].cells[0].text, table.rows[0].cells[1].text = "Port", "Owner"
    for i in range(100):
        cells = table.add_row().cells
        cells[0].text, cells[1].text = f"Port {i}", "Asha"
    out = io.BytesIO()
    doc.save(out)

    text = parser.parse(out.getvalue(), "net.docx")
    assert "| Port | Owner |\n| --- | --- |\n| Port 0 | Asha |" in text

    server.PARSERS["docx"], fake = parser, server.PARSERS["docx"]
    try:
        chunks = server.parse_to_chunks(out.getvalue(), "net.docx", "docx", 512, 50)
    finally:
        server.PARSERS["docx"] = fake
    assert not any("base64" in c.content for c in chunks)
    assert "UPS power" in chunks[0].content and len(chunks) > 3
    assert all(c.content.startswith("| Port | Owner |") for c in chunks[1:])
    assert all(json.loads(c.metadata)["header_chars"] for c in chunks[1:])
