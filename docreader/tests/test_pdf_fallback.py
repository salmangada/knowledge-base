"""Order of the PDF fallback chain: pymupdf4llm -> MarkItDown -> RapidOCR.

The real parsers package is loaded under another name, because conftest
replaces "parsers" with stand-ins for the server tests. Each step is stubbed,
so no PDF library is needed.
"""
import importlib.util
import pathlib
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parent.parent


def _load_pdf_parser():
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
LONG = "x" * pdf.MIN_DOCUMENT_CHARS


class Step:
    def __init__(self, result=None, error=None):
        self.result, self.error, self.calls = result, error, 0

    def __call__(self, content, file_name):
        self.calls += 1
        if self.error:
            raise self.error
        return self.result


def make(pymupdf, markitdown, ocr):
    parser = pdf.PDFParser()
    parser._mineru_checked = True  # no MinerU
    parser._pymupdf = type("P", (), {"parse": staticmethod(pymupdf)})()
    parser._markitdown = type("M", (), {"parse": staticmethod(markitdown)})()
    parser._parse_scanned_pdf = ocr
    return parser


def test_pymupdf_result_is_used_first():
    steps = Step("# Title\n" + LONG), Step(LONG), Step(LONG)
    assert make(*steps).parse(b"", "a.pdf").startswith("# Title")
    assert [s.calls for s in steps] == [1, 0, 0]


@pytest.mark.parametrize("pymupdf", [Step("short"), Step(error=RuntimeError("bad pdf"))])
def test_markitdown_comes_before_ocr(pymupdf):
    markitdown, ocr = Step("from markitdown " + LONG), Step(LONG)
    assert make(pymupdf, markitdown, ocr).parse(b"", "a.pdf").startswith("from markitdown")
    assert ocr.calls == 0


@pytest.mark.parametrize("markitdown", [Step(""), Step("p. 1"), Step(error=ValueError("x"))])
def test_ocr_runs_when_no_text_layer_has_enough_text(markitdown):
    ocr = Step("<!-- PAGE 1 -->\n\nscanned words")
    assert make(Step("p. 1"), markitdown, ocr).parse(b"", "a.pdf") == ocr.result
    assert ocr.calls == 1


def test_longest_partial_result_when_ocr_finds_nothing():
    parser = make(Step("p. 1"), Step("a short page"), Step(""))
    assert parser.parse(b"", "a.pdf") == "a short page"


def test_empty_when_nothing_found():
    parser = make(Step(""), Step(None), Step(error=RuntimeError("no ocr")))
    assert parser.parse(b"", "a.pdf") == ""
