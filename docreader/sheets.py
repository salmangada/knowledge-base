"""Spreadsheet and CSV rows as Markdown tables."""

from __future__ import annotations

import csv
import datetime
import io
from collections import Counter
from itertools import islice

csv.field_size_limit(2**31 - 1)

_SEPARATORS = ",;\t|"
_SAMPLE_ROWS = 50
# Rows searched for the column names; the ones above them are titles.
_MAX_TITLE_ROWS = 10


def rows_markdown(rows) -> str:
    """Rows as a Markdown table, without empty rows and columns. Title rows
    above the column names become lines of text before the table."""
    table = [[_cell(value) for value in row] for row in rows]
    table = [row for row in table if any(row)]
    if not table:
        return ""
    width = max(map(len, table))
    table = [row + [""] * (width - len(row)) for row in table]
    used = [i for i in range(width) if any(row[i] for row in table)]
    table = [[row[i] for i in used] for row in table]

    header = _header_row(table)
    parts = [" ".join(filter(None, row)) for row in table[:header]]
    lines = ["| " + " | ".join(row) + " |" for row in table[header:]]
    lines.insert(1, "| " + " | ".join(["---"] * len(used)) + " |")
    return "\n\n".join(parts + ["\n".join(lines)])


def csv_markdown(text: str) -> str:
    return rows_markdown(csv.reader(io.StringIO(text, newline=""), delimiter=_separator(text)))


def _cell(value) -> str:
    if value is None or value != value:  # NaN and NaT differ from themselves
        return ""
    if isinstance(value, datetime.datetime) and value.time() == datetime.time.min:
        value = value.date()
    return " ".join(str(value).split()).replace("|", "\\|")


def _header_row(table: list[list[str]]) -> int:
    """The first row that fills more than half as many cells as the fullest."""
    filled = [sum(map(bool, row)) for row in table]
    need = max(filled) / 2
    return next((i for i, n in enumerate(filled[:_MAX_TITLE_ROWS]) if n > need), 0)


def _separator(text: str) -> str:
    """The separator that gives the most rows the same number of columns."""
    best, best_score = ",", (0.0, 0)
    for sep in _SEPARATORS:
        rows = islice(csv.reader(io.StringIO(text, newline=""), delimiter=sep), _SAMPLE_ROWS)
        widths = Counter(len(row) for row in rows if any(row))
        if not widths:
            continue
        columns, count = widths.most_common(1)[0]
        score = (count / sum(widths.values()), columns)
        if columns > 1 and score > best_score:
            best, best_score = sep, score
    return best
