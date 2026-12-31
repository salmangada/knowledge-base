"""Clean Markdown of what is not text before it is chunked."""

from __future__ import annotations

import re

_INLINE_IMAGE_RE = re.compile(r"!\[([^\]]{0,2000})\]\(\s*<?data:[^)]*\)", re.IGNORECASE)
_HTML_IMAGE_RE = re.compile(
    r"""<img\b[^>]*?\bsrc\s*=\s*(?:"data:[^"]*"|'data:[^']*'|data:[^\s>]*)[^>]*>""", re.IGNORECASE)
_ALT_RE = re.compile(r"""\balt\s*=\s*(?:"([^"]*)"|'([^']*)')""", re.IGNORECASE)
# "[image1]: <data:…>", which "![alt][image1]" refers to.
_DEFINITION_RE = re.compile(
    r"^[ ]{0,3}\[([^\]\n]+)\]:[ \t]*<?data:[^\s>]*>?(?:[ \t]+\"[^\"\n]*\")?[ \t]*(?:\n|$)", re.IGNORECASE | re.MULTILINE)
_REFERENCE_RE = re.compile(r"!\[([^\]]{0,2000})\]\[([^\]\n]*)\]")

# An empty header row, its separator row and the first data row.
_UNNAMED_COLUMNS_RE = re.compile(
    r"^\|(?:[ \t]*\|)+[ \t]*\n(\|(?:[ \t]*:?-{2,}:?[ \t]*\|)+[ \t]*)\n(\|.*\|[ \t]*)$", re.MULTILINE)


def drop_embedded_images(text: str) -> str:
    """Replace images stored in the text itself by their description."""
    if "data:" not in text.lower():
        return text
    text = _INLINE_IMAGE_RE.sub(lambda m: _description(m.group(1)), text)
    text = _HTML_IMAGE_RE.sub(_html_description, text)
    embedded = {m.group(1).lower() for m in _DEFINITION_RE.finditer(text)}
    if embedded:
        text = _DEFINITION_RE.sub("", text)
        text = _REFERENCE_RE.sub(
            lambda m: _description(m.group(1)) if (m.group(2) or m.group(1)).lower() in embedded else m.group(0), text)
    return text


def _description(alt: str) -> str:
    alt = " ".join(alt.split())
    return f"[Image: {alt}]" if alt else ""


def _html_description(m: re.Match) -> str:
    alt = _ALT_RE.search(m.group(0))
    return _description((alt.group(1) or alt.group(2) or "") if alt else "")


def name_table_columns(text: str) -> str:
    """Use the first row as the column names of tables that have none, as
    tables from Word do."""
    return _UNNAMED_COLUMNS_RE.sub(r"\2\n\1", text)
