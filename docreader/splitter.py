import bisect
import logging
import re
from typing import List, NamedTuple, Optional, Tuple

logger = logging.getLogger(__name__)

# Stored with every chunk. Raise it, and splitterVersion in the Go service, when
# chunks are cut differently, so that chunks cut the old way are not reused.
SPLITTER_VERSION = 2

# A markdown heading line.
_HEADING_LINE_RE = re.compile(r"^#{1,6}\s+\S")
# A page marker written by the PDF parsers (provenance reads these).
_MARKER_LINE_RE = re.compile(r"^<!-- PAGE \d+ -->$")

# No chunk is longer than this (or chunk_size, if that is larger), so that every
# embedding model can read it.
MAX_CHUNK_CHARS = 2000
# A section shorter than this, or than a third of chunk_size, is joined with a
# neighbour.
SHORT_CHARS = 150
# Room kept for the headings above a long block.
_HEADING_ROOM = 200

# A markdown table: header row, separator row, data rows.
_TABLE_RE = re.compile(
    r"(?m)(?P<header>^\|.*\|[ \t]*\r?\n(?:[ \t]*\r?\n)?^\|\s*:?--+.*)(?:\r?\n^\|.*\|[ \t]*)*")
# Blocks that stay whole up to the limit: fenced code and math.
_WHOLE_BLOCKS = [
    re.compile(r"```[\s\S]*?```"),
    re.compile(r"\$\$[\s\S]*?\$\$"),
]
# Inline spans a long paragraph is never cut inside.
_PROTECTED_INLINE = re.compile(r"!\[[^\]\n]*\]\([^)\n]*\)|\[[^\]\n]*\]\([^)\n]*\)|<!-- PAGE \d+ -->")
# Where an oversized paragraph may be cut, coarsest first: lines, sentence
# ends, clauses, words. The separator stays with the text before it.
_SPLIT_LEVELS = [
    re.compile(r"\n"),
    re.compile(r"(?<=[.!?])\s+"),
    re.compile(r"(?<=[;:])\s+"),
    re.compile(r"(?<=,)\s+"),
    re.compile(r"\s+"),
]

HEADING, MARKER, BODY, ROW = "heading", "marker", "body", "row"


class _Unit(NamedTuple):
    start: int
    end: int
    kind: str  # heading, marker, body or (table) row
    level: int = 0  # of a heading


class _Chunk(NamedTuple):
    start: int
    end: int
    level: int  # of the section it starts in; 0 before the first heading
    opens: bool  # starts with a heading


class TextSplitter:
    """Structure-aware splitter.

    The text is cut into blocks: paragraphs and list items (separated by
    blank lines), heading lines, page markers, tables, code and math blocks.
    Chunks are packed from whole blocks up to chunk_size, so a chunk ends
    where a paragraph, list item or table row ends.

    - Every heading starts a new chunk, so a section never begins at the
      tail of the previous section's chunk; consecutive headings and the
      page markers before them stay with the content that follows.
    - Short sections are the exception: one under short_chars is joined with
      its first sub-section, or with a section next to it at the same level.
    - A table longer than chunk_size is cut between rows, the first of which
      stays with the header.
    - A paragraph longer than chunk_size is cut at line breaks, then sentence
      ends, clauses and, last, words, never inside a link.
    - Code and math blocks are cut only when over MAX_CHUNK_CHARS.
    - Overlap: when a section continues into the next chunk, the last whole
      pieces of the previous chunk that fit in chunk_overlap are repeated.
      Nothing is repeated across a heading, and no table rows.

    Every chunk is a slice of the normalized text (see split_with_offsets),
    starting and ending on non-whitespace.
    """

    def __init__(self, chunk_size: int = 512, chunk_overlap: int = 50, separators: List[str] = None):
        self.chunk_size = max(1, chunk_size)
        self.chunk_overlap = max(0, chunk_overlap)
        self.short_chars = min(SHORT_CHARS, self.chunk_size // 3)
        self.max_chars = max(MAX_CHUNK_CHARS, self.chunk_size + self.short_chars)
        # separators is accepted for compatibility; the cut points are fixed.

    def split(self, text: str) -> List[str]:
        return [chunk for chunk, _, _ in self.split_with_offsets(text)[1]]

    def split_with_offsets(self, text: str) -> Tuple[str, List[Tuple[str, int, int]]]:
        """Split text and say where each chunk is.

        Returns the normalized text the chunks were cut from (stripped, runs
        of blank lines collapsed) and (chunk, start, end) for each chunk, with
        normalized[start:end] == chunk. Chunks are in document order; with
        overlap, a chunk starts before the previous one ends.
        """
        if not text:
            return "", []
        text = re.sub(r"\n{3,}", "\n\n", text.strip())
        if not text:
            return "", []
        units = self._units(text)
        chunks = self._join_short(self._pack(units))
        return text, [(text[c.start:c.end], c.start, c.end) for c in chunks]

    # ---------- blocks ----------

    def _units(self, text: str) -> List[_Unit]:
        """Cut text into units: headings, markers, table rows and body blocks,
        with long ones cut into pieces. Units are in order, do not overlap,
        and only whitespace lies between them."""
        units: List[_Unit] = []
        pos = 0
        for start, end, is_table in _blocks(text):
            if start > pos:
                self._plain_units(text, pos, start, units)
            s, e = _trim(text, start, end)
            if is_table and e - s > self.chunk_size:
                units.extend(_Unit(a, b, ROW) for a, b in _table_rows(text, s, e))
            elif s < e:
                units.append(_Unit(s, e, BODY))
            pos = end
        if pos < len(text):
            self._plain_units(text, pos, len(text), units)
        return [piece for unit in units for piece in self._limit(text, unit)]

    def _limit(self, text: str, unit: _Unit) -> List[_Unit]:
        """unit, cut into pieces when too long for a chunk: at a blank line,
        a line end or a space, or else anywhere."""
        size = self.max_chars - _HEADING_ROOM
        if unit.end - unit.start <= size:
            return [unit]
        kind = ROW if unit.kind == ROW else BODY
        pieces, start = [], unit.start
        while unit.end - start > size:
            stop = start + size
            cuts = (text.rfind(sep, start + size // 2, stop) for sep in ("\n\n", "\n", " "))
            cut = next((c for c in cuts if c > 0), stop)
            pieces.append(_Unit(*_trim(text, start, cut), kind))
            start, _ = _trim(text, cut, unit.end)
        return pieces + [_Unit(start, unit.end, kind)]

    def _plain_units(self, text: str, begin: int, end: int, out: List[_Unit]) -> None:
        """Paragraphs of text[begin:end], with heading and marker lines as
        units of their own."""
        for p_start, p_end in _paragraphs(text, begin, end):
            run_start = None
            line_start = p_start
            while line_start < p_end:
                nl = text.find("\n", line_start, p_end)
                line_end = p_end if nl < 0 else nl
                line = text[line_start:line_end].strip()
                kind = HEADING if _HEADING_LINE_RE.match(line) else MARKER if _MARKER_LINE_RE.match(line) else None
                if kind:
                    if run_start is not None:
                        self._body_units(text, run_start, line_start, out)
                        run_start = None
                    s, e = _trim(text, line_start, line_end)
                    level = len(line) - len(line.lstrip("#")) if kind == HEADING else 0
                    out.append(_Unit(s, e, kind, level))
                elif run_start is None and line:
                    run_start = line_start
                line_start = line_end + 1
            if run_start is not None:
                self._body_units(text, run_start, p_end, out)

    def _body_units(self, text: str, start: int, end: int, out: List[_Unit]) -> None:
        start, end = _trim(text, start, end)
        if start >= end:
            return
        if end - start <= self.chunk_size:
            out.append(_Unit(start, end, BODY))
            return
        inline = [(m.start() + start, m.end() + start) for m in _PROTECTED_INLINE.finditer(text[start:end])]
        for s, e in self._cut(text, start, end, 0, inline):
            out.append(_Unit(s, e, BODY))

    def _cut(self, text: str, start: int, end: int, level: int, inline) -> List[Tuple[int, int]]:
        """Cut text[start:end] into pieces of at most chunk_size where
        possible, at the coarsest separator that works."""
        if end - start <= self.chunk_size or level >= len(_SPLIT_LEVELS):
            return [(start, end)]
        points = [m.end() + start for m in _SPLIT_LEVELS[level].finditer(text[start:end])
                  if not any(a < m.start() + start < b for a, b in inline)]
        if not points:
            return self._cut(text, start, end, level + 1, inline)
        pieces, pos = [], start
        for p in points + [end]:
            s, e = _trim(text, pos, p)
            if s < e:
                pieces.extend(self._cut(text, s, e, level + 1, inline))
            pos = p
        return pieces

    # ---------- packing ----------

    def _pack(self, units: List[_Unit]) -> List[_Chunk]:
        chunks: List[_Chunk] = []
        current: List[_Unit] = []
        level = 0  # of the section the next chunk starts in

        def has_body(us):
            return any(u.kind in (BODY, ROW) for u in us)

        def emit(us: List[_Unit]) -> None:
            nonlocal level
            first = next((u for u in us if u.kind != MARKER), us[0])
            opens = first.kind == HEADING
            chunks.append(_Chunk(us[0].start, us[-1].end, first.level if opens else level, opens))
            level = next((u.level for u in reversed(us) if u.kind == HEADING), level)

        def flush(overlap: bool) -> List[_Unit]:
            """Emit current up to its last body unit; return what the next
            chunk starts with: trailing headings and markers, after the
            overlap pieces when overlap is wanted."""
            last = max(i for i, u in enumerate(current) if u.kind in (BODY, ROW))
            body, tail = current[: last + 1], current[last + 1:]
            emit(body)
            carry: List[_Unit] = []
            if overlap and self.chunk_overlap > 0:
                for i in range(len(body) - 1, 0, -1):  # never the whole chunk
                    if body[i].kind == ROW or body[-1].end - body[i].start > self.chunk_overlap:
                        break
                    if body[i].kind == BODY:
                        carry = body[i:]
            return carry + tail

        for unit in units:
            if current and has_body(current):
                if unit.kind == HEADING:
                    current = flush(overlap=False)
                elif unit.kind in (BODY, ROW) and unit.end - current[0].start > self.chunk_size:
                    current = flush(overlap=True)
                    # The overlap only goes in if the unit still fits after it.
                    while current and current[0].kind == BODY and unit.end - current[0].start > self.chunk_size:
                        current = current[1:]
            if current and unit.end - current[0].start > self.max_chars:
                emit(current)  # a long run of headings without text
                current = []
            current.append(unit)
        if current and has_body(current):
            flush(overlap=False)
        elif current and chunks and current[-1].end - chunks[-1].start <= self.max_chars:
            # Only headings or markers after the last body unit: they end the
            # last chunk rather than standing alone.
            chunks[-1] = chunks[-1]._replace(end=current[-1].end)
        elif current:
            emit(current)
        return chunks

    def _join_short(self, chunks: List[_Chunk]) -> List[_Chunk]:
        """Join short sections with a neighbour, and a very short end of a
        section with the text before it."""
        joined: List[_Chunk] = []
        for i, chunk in enumerate(chunks):
            after = chunks[i + 1] if i + 1 < len(chunks) else None
            if joined and self._belong_together(joined[-1], chunk, after):
                joined[-1] = joined[-1]._replace(end=chunk.end)
            else:
                joined.append(chunk)
        return joined

    def _belong_together(self, last: _Chunk, chunk: _Chunk, after: Optional[_Chunk]) -> bool:
        if chunk.end - last.start > self.chunk_size + self.short_chars:
            return False
        size = chunk.end - chunk.start
        short_start = last.opens and last.end - last.start < self.short_chars
        if not chunk.opens:  # the same section goes on
            return short_start or size < self.short_chars // 2
        if chunk.level < last.level:  # a new section one level up
            return False
        # A short section goes with the one before it, unless its text goes on
        # in the next chunk or it has a sub-section to go with.
        complete = after is None or (after.opens and after.level <= chunk.level)
        return short_start or (complete and size < self.short_chars)


class TableHeaders:
    """The header of the table a chunk starts in."""

    def __init__(self, text: str):
        self.starts: List[int] = []
        self.tables: List[Tuple[int, str]] = []  # end, header and separator rows
        for start, end, is_table in _blocks(text):
            if is_table:
                self.starts.append(start)
                self.tables.append((end, _TABLE_RE.match(text, start, end).group("header") + "\n"))

    def above(self, start: int) -> str:
        """The header and separator rows of the table whose later rows begin
        at start, or an empty string."""
        i = bisect.bisect_left(self.starts, start) - 1
        if i < 0 or start >= self.tables[i][0]:
            return ""
        return self.tables[i][1]


def _blocks(text: str) -> List[Tuple[int, int, bool]]:
    """Tables, code and math blocks as (start, end, is_table), in order. A
    table inside a code block is code."""
    found = [(m.start(), m.end(), True) for m in _TABLE_RE.finditer(text)]
    for pattern in _WHOLE_BLOCKS:
        found.extend((m.start(), m.end(), False) for m in pattern.finditer(text))
    merged: List[Tuple[int, int, bool]] = []
    for start, end, is_table in sorted(found):
        if merged and start < merged[-1][1]:
            merged[-1] = (merged[-1][0], max(merged[-1][1], end), False)
        else:
            merged.append((start, end, is_table))
    return merged


def _table_rows(text: str, start: int, end: int) -> List[Tuple[int, int]]:
    """The rows of a table; the first one includes the header."""
    header_end = _TABLE_RE.match(text, start, end).end("header")
    rows, pos = [], start
    line_end = text.find("\n", header_end + 1, end)  # of the first data row
    while line_end >= 0:
        rows.append(_trim(text, pos, line_end))
        pos = line_end + 1
        line_end = text.find("\n", pos, end)
    rows.append(_trim(text, pos, end))
    return rows


def _trim(text: str, start: int, end: int) -> Tuple[int, int]:
    while start < end and text[start].isspace():
        start += 1
    while end > start and text[end - 1].isspace():
        end -= 1
    return start, end


def _paragraphs(text: str, begin: int, end: int):
    """Spans of text[begin:end] between blank lines."""
    pos = begin
    for m in re.finditer(r"\n[ \t]*\n", text[begin:end]):
        yield pos, begin + m.start()
        pos = begin + m.end()
    yield pos, end
