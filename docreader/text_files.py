"""Decode text and CSV files."""

from __future__ import annotations

import codecs

_MARKERS = ((codecs.BOM_UTF8, "utf-8-sig"), (codecs.BOM_UTF16_LE, "utf-16"), (codecs.BOM_UTF16_BE, "utf-16"))
# Share of non-Latin letters from which a detected encoding is trusted.
MIN_NON_LATIN = 0.3


def decode_text(data: bytes) -> str:
    """The text of a file: by its byte order mark, as UTF-8, in a detected
    non-Latin encoding, or as Windows Western European."""
    for marker, encoding in _MARKERS:
        if data.startswith(marker):
            return data.decode(encoding, errors="replace")
    try:
        return data.decode("utf-8")
    except UnicodeDecodeError:
        pass
    text = _detect_non_latin(data)
    if text is not None:
        return text
    try:
        return data.decode("cp1252")
    except UnicodeDecodeError:
        return data.decode("latin-1")


def _detect_non_latin(data: bytes) -> str | None:
    """Text in a Cyrillic, Greek, Asian, … encoding, or None. Guesses between
    Latin encodings are not reliable enough to use."""
    try:
        from charset_normalizer import from_bytes
    except ImportError:
        return None
    best = from_bytes(data).best()
    if best is None:
        return None
    text = str(best)
    letters = [c for c in text if c.isalpha()]
    other = sum(1 for c in letters if ord(c) >= 0x370)  # Greek is the first script after Latin
    return text if letters and other / len(letters) >= MIN_NON_LATIN else None
