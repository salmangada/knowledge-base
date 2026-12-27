"""Clean page furniture out of PDF text with ``<!-- PAGE n -->`` markers.

PDF text keeps what was printed on every page: a running header ("Acme |
Manual | Rev 4"), a footer ("Page 4"), and a table that continues on the
next page under a repeated header row. In chunks these split sections and
tables and add noise to every embedding, so:

- lines repeated at the top or bottom of many pages, and page numbers there,
  are removed;
- a table that ends a page and continues at the top of the next one under
  the same header row is joined into one table (the next page's marker moves
  after it, so the table counts as being on the page where it starts).

Text without page markers is returned unchanged.
"""

from __future__ import annotations

import re
from collections import Counter

_MARKER_RE = re.compile(r"<!-- PAGE \d+ -->")
_PAGE_NUMBER_RE = re.compile(r"^(page\s+)?\d+(\s*(of|/)\s*\d+)?$", re.IGNORECASE)
_TABLE_SEPARATOR_RE = re.compile(r"^\|\s*:?-{2,}")
# A repeated line that only differs by its page number ("Rev 4 | Page 7").
_PAGE_TOKEN_RE = re.compile(r"\bpage\s*\d+", re.IGNORECASE)

# A line is furniture when it sits among the first or last EDGE_LINES lines
# of at least MIN_PAGES pages, and of at least MIN_SHARE of all pages, and is
# at most MAX_FURNITURE_CHARS long.
EDGE_LINES = 2
MIN_PAGES = 3
MIN_SHARE = 0.4
MAX_FURNITURE_CHARS = 150


def clean_pdf_text(text: str) -> str:
    markers = list(_MARKER_RE.finditer(text))
    if len(markers) < 2:
        return text
    head = text[: markers[0].start()].strip()
    pages = []
    for i, m in enumerate(markers):
        end = markers[i + 1].start() if i + 1 < len(markers) else len(text)
        pages.append([m.group(0), text[m.end():end].strip("\n").split("\n")])

    _drop_furniture(pages)
    _join_tables(pages)

    parts = [head] if head else []
    for marker, lines in pages:
        body = _collapse_blank_lines(lines)
        parts.append(f"{marker}\n\n{body}" if body else marker)
    return "\n\n".join(parts)


def _key(line: str) -> str:
    """The line as compared across pages: as is, except that a line with a
    page number ("Rev 4 | Page 7") matches the same line on other pages."""
    s = line.strip().lower()
    return _PAGE_TOKEN_RE.sub("page #", s) if _PAGE_TOKEN_RE.search(s) else s


def _edges(lines: list[str]) -> list[int]:
    """Indexes of the first and last EDGE_LINES non-blank lines."""
    filled = [i for i, line in enumerate(lines) if line.strip()]
    return sorted(set(filled[:EDGE_LINES] + filled[-EDGE_LINES:]))


def _drop_furniture(pages) -> None:
    seen = Counter()
    for _, lines in pages:
        seen.update({_key(lines[i]) for i in _edges(lines) if len(lines[i].strip()) <= MAX_FURNITURE_CHARS})
    threshold = max(MIN_PAGES, MIN_SHARE * len(pages))
    repeated = {k for k, n in seen.items() if n >= threshold and k}
    for page in pages:
        lines = page[1]
        drop = {i for i in _edges(lines)
                if len(lines[i].strip()) <= MAX_FURNITURE_CHARS
                and (_key(lines[i]) in repeated or _PAGE_NUMBER_RE.match(lines[i].strip()))}
        page[1] = [line for i, line in enumerate(lines) if i not in drop]


def _is_row(line: str) -> bool:
    s = line.strip()
    return len(s) > 1 and s.startswith("|") and s.endswith("|")


def _join_tables(pages) -> None:
    for i in range(len(pages) - 1):
        prev, nxt = pages[i][1], pages[i + 1][1]
        # The table that ends this page: its header is the first row of the
        # last run of rows, followed by a separator row.
        end = len(prev)
        while end and not prev[end - 1].strip():
            end -= 1
        start = end
        while start and _is_row(prev[start - 1]):
            start -= 1
        if end - start < 2 or not _TABLE_SEPARATOR_RE.match(prev[start + 1].strip()):
            continue
        header = _key(prev[start])
        # The next page must open with the same header and a separator.
        first = next((j for j, line in enumerate(nxt) if line.strip()), None)
        if first is None or first + 1 >= len(nxt):
            continue
        if _key(nxt[first]) != header or not _TABLE_SEPARATOR_RE.match(nxt[first + 1].strip()):
            continue
        rows_end = first + 2
        while rows_end < len(nxt) and _is_row(nxt[rows_end]):
            rows_end += 1
        prev[end:end] = nxt[first + 2: rows_end]
        del nxt[: rows_end]


def _collapse_blank_lines(lines: list[str]) -> str:
    return re.sub(r"\n{3,}", "\n\n", "\n".join(lines)).strip("\n")
