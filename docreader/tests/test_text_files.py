"""Text files are read in the encoding they were written in."""
import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))

from text_files import decode_text  # noqa: E402


def test_unicode_files_with_and_without_a_marker():
    for encoding in ("utf-8", "utf-8-sig", "utf-16", "utf-16-le", "utf-16-be"):
        data = "José, Köln, 東京".encode(encoding)
        if encoding == "utf-16-le":
            data = b"\xff\xfe" + data
        if encoding == "utf-16-be":
            data = b"\xfe\xff" + data
        assert decode_text(data) == "José, Köln, 東京", encoding


def test_windows_files():
    text = "He said “yes” – it’s fine for José, mañana, 5 €"
    assert decode_text(text.encode("cp1252")) == text


def test_any_bytes_can_be_read():
    assert decode_text(bytes(range(256))).startswith("\x00\x01")
    assert decode_text(b"") == ""
