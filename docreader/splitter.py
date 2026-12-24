import re
import logging
from typing import List, NamedTuple, Tuple

logger = logging.getLogger(__name__)

# A markdown heading line.
_HEADING_LINE_RE = re.compile(r"^#{1,6}\s+\S")
# A page marker written by the PDF parsers (provenance reads these).
_MARKER_LINE_RE = re.compile(r"^<!-- PAGE \d+ -->$")

# Blocks that are never split, whatever their size: a markdown table (header
# row, separator row, data rows), a fenced code block, a math block.
_PROTECTED_BLOCKS = [
    re.compile(r"(?m)^\|.*\|[ \t]*\r?\n(?:[ \t]*\r?\n)?^\|\s*:?--+.*(?:\r?\n^\|.*\|[ \t]*)*"),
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

HEADING, MARKER, BODY = "heading", "marker", "body"


class _Unit(NamedTuple):
    start: int
    end: int
    kind: str  # heading, marker or body


class TextSplitter:
    """Structure-aware splitter.

    The text is cut into blocks: paragraphs and list items (separated by
    blank lines), heading lines, page markers, and tables, code and math
    blocks, which are never split. Chunks are packed from whole blocks up to
    chunk_size, so a chunk ends where a paragraph, list item or table ends.

    - Every heading starts a new chunk, so a section never begins at the
      tail of the previous section's chunk; consecutive headings and the
      page markers before them stay with the content that follows.
    - Only a paragraph longer than chunk_size is cut inside: at line breaks,
      then sentence ends, clauses and, last, words, never inside a link.
    - Overlap: when a section continues into the next chunk, the last whole
      pieces of the previous chunk that fit in chunk_overlap are repeated.
      Nothing is repeated across a heading.

    Every chunk is a slice of the normalized text (see split_with_offsets),
    starting and ending on non-whitespace.
    """

    def __init__(self, chunk_size: int = 512, chunk_overlap: int = 50, separators: List[str] = None):
        self.chunk_size = max(1, chunk_size)
        self.chunk_overlap = max(0, chunk_overlap)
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
        return text, [(text[s:e], s, e) for s, e in self._pack(units)]

    # ---------- blocks ----------

    def _units(self, text: str) -> List[_Unit]:
        """Cut text into units: headings, markers and body blocks, with any
        body block longer than chunk_size cut into pieces. Units are in order,
        do not overlap, and only whitespace lies between them."""
        protected = []
        for pattern in _PROTECTED_BLOCKS:
            protected.extend((m.start(), m.end()) for m in pattern.finditer(text) if m.group(0).strip())
        protected = _merge_ranges(protected)

        units: List[_Unit] = []
        pos = 0
        for start, end in protected:
            if start > pos:
                self._plain_units(text, pos, start, units)
            s, e = _trim(text, start, end)
            if s < e:
                units.append(_Unit(s, e, BODY))  # never split, even when oversized
            pos = end
        if pos < len(text):
            self._plain_units(text, pos, len(text), units)
        return units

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
                    out.append(_Unit(s, e, kind))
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

    def _pack(self, units: List[_Unit]) -> List[Tuple[int, int]]:
        chunks: List[Tuple[int, int]] = []
        current: List[_Unit] = []

        def has_body(us):
            return any(u.kind == BODY for u in us)

        def flush(overlap: bool) -> List[_Unit]:
            """Emit current up to its last body unit; return what the next
            chunk starts with: trailing headings and markers, after the
            overlap pieces when overlap is wanted."""
            last = max(i for i, u in enumerate(current) if u.kind == BODY)
            body, tail = current[: last + 1], current[last + 1:]
            chunks.append((body[0].start, body[-1].end))
            carry: List[_Unit] = []
            if overlap and self.chunk_overlap > 0:
                for i in range(len(body) - 1, 0, -1):  # never the whole chunk
                    if body[-1].end - body[i].start > self.chunk_overlap:
                        break
                    if body[i].kind == BODY:
                        carry = body[i:]
            return carry + tail

        for unit in units:
            if current and has_body(current):
                if unit.kind == HEADING:
                    current = flush(overlap=False)
                elif unit.kind == BODY and unit.end - current[0].start > self.chunk_size:
                    current = flush(overlap=True)
                    # The overlap only goes in if the unit still fits after it.
                    while current and current[0].kind == BODY and unit.end - current[0].start > self.chunk_size:
                        current = current[1:]
            current.append(unit)
        if current and has_body(current):
            flush(overlap=False)
        elif current and chunks:
            # Only headings or markers after the last body unit: they end the
            # last chunk rather than standing alone.
            s, _ = chunks[-1]
            chunks[-1] = (s, current[-1].end)
        elif current:
            chunks.append((current[0].start, current[-1].end))
        return chunks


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


def _merge_ranges(ranges: List[Tuple[int, int]]) -> List[Tuple[int, int]]:
    merged: List[Tuple[int, int]] = []
    for s, e in sorted(ranges):
        if merged and s <= merged[-1][1]:
            merged[-1] = (merged[-1][0], max(merged[-1][1], e))
        else:
            merged.append((s, e))
    return merged
