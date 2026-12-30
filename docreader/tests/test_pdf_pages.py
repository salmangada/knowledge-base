"""Reading PDF pages with the worker pool gives exactly the in-process result.

Needs PyMuPDF and pymupdf4llm (the DocReader image has them; the slim test
requirements do not), so it is skipped without them. Run it in the image:
see the DocReader section of CONTRIBUTING.md.
"""
import importlib
import importlib.util
import pathlib
import sys

import pytest

pymupdf = pytest.importorskip("pymupdf")
pytest.importorskip("pymupdf4llm")

ROOT = pathlib.Path(__file__).resolve().parent.parent


def _load_pdf_parser():
    # The real parsers package, under another name: conftest replaces
    # "parsers" with stand-ins for the server tests.
    name = "real_parsers"
    if name not in sys.modules:
        spec = importlib.util.spec_from_file_location(
            name, ROOT / "parsers" / "__init__.py",
            submodule_search_locations=[str(ROOT / "parsers")])
        package = importlib.util.module_from_spec(spec)
        sys.modules[name] = package
        spec.loader.exec_module(package)
    return importlib.import_module(f"{name}.pdf_parser")


pdf = _load_pdf_parser()
import parse_stats  # noqa: E402


def make_pdf(pages: int) -> bytes:
    doc = pymupdf.open()
    for n in range(pages):
        page = doc.new_page()
        page.insert_text((72, 72), f"Chapter {n + 1}", fontsize=20)
        page.insert_text((72, 120), f"Page {n + 1} explains topic number {n + 1} in some detail.", fontsize=11)
    data = doc.tobytes()
    doc.close()
    return data


@pytest.fixture
def workers(monkeypatch):
    def set_workers(n):
        monkeypatch.setenv("PDF_PAGE_WORKERS", str(n))
        monkeypatch.setenv("PDF_WORKER_THREADS", "1")
    yield set_workers
    pdf._drop_pool()


def parse(content: bytes):
    record = parse_stats.begin()
    text = pdf.PyMuPDFParser().parse(content, "book.pdf")
    return text, dict(record)


def test_workers_read_the_same_text_in_page_order(workers):
    content = make_pdf(pdf.PARALLEL_MIN_PAGES + 9)  # several tasks, the last one short

    workers(1)
    serial, serial_stats = parse(content)
    workers(2)
    parallel, parallel_stats = parse(content)

    assert parallel == serial
    assert parallel.index("<!-- PAGE 1 -->") < parallel.index("<!-- PAGE 2 -->") < parallel.index(
        f"<!-- PAGE {pdf.PARALLEL_MIN_PAGES + 9} -->")
    assert serial_stats["processes"] == 1
    assert parallel_stats == {**serial_stats, "processes": 2}
    assert parallel_stats["pages"] == pdf.PARALLEL_MIN_PAGES + 9 and parallel_stats["ocr_pages"] == 0


def test_small_pdfs_are_read_in_process(workers):
    workers(4)
    _, stats = parse(make_pdf(pdf.PARALLEL_MIN_PAGES - 1))
    assert stats["processes"] == 1


def test_a_failing_pool_falls_back_to_reading_in_process(workers, monkeypatch):
    workers(2)

    def broken(self, *args):
        raise RuntimeError("a worker process died")

    monkeypatch.setattr(pdf.PyMuPDFParser, "_read_in_workers", broken)
    text, stats = parse(make_pdf(pdf.PARALLEL_MIN_PAGES + 1))
    assert "<!-- PAGE 1 -->" in text and f"<!-- PAGE {pdf.PARALLEL_MIN_PAGES + 1} -->" in text
    assert stats["processes"] == 1
