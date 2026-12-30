"""Test setup for DocReader.

Generates the gRPC stubs from proto/docreader.proto into a temp directory and
replaces the heavy parsers (PDF, OCR, Office) with a plain-text stand-in, so
the streaming protocol can be tested without those libraries installed.
"""
import pathlib
import sys
import types

import pytest

ROOT = pathlib.Path(__file__).resolve().parent.parent
# Import top-level DocReader modules the way the server does.
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))


class FakeParser:
    """Treats every file as UTF-8 text."""

    def parse(self, content: bytes, file_name: str) -> str:
        return content.decode("utf-8")


def _install_fake_parsers():
    package = types.ModuleType("parsers")
    package.__path__ = []
    sys.modules["parsers"] = package
    for module, cls in [
        ("pdf_parser", "PDFParser"),
        ("docx_parser", "DocxParser"),
        ("excel_parser", "ExcelParser"),
        ("image_parser", "ImageParser"),
        ("text_parser", "TextParser"),
    ]:
        mod = types.ModuleType(f"parsers.{module}")
        setattr(mod, cls, FakeParser)
        sys.modules[f"parsers.{module}"] = mod


@pytest.fixture(scope="session")
def server(tmp_path_factory):
    """The server module, imported with generated stubs and fake parsers."""
    from grpc_tools import protoc

    out = tmp_path_factory.mktemp("stubs")
    proto_dir = ROOT / "proto"
    rc = protoc.main([
        "protoc", f"-I{proto_dir}", f"--python_out={out}",
        f"--grpc_python_out={out}", str(proto_dir / "docreader.proto"),
    ])
    assert rc == 0, "protoc failed"
    sys.path.insert(0, str(out))
    sys.path.insert(0, str(ROOT))
    _install_fake_parsers()
    import server as server_module
    return server_module
