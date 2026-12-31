"""Compute chunk page/section provenance in a single pass.

Scans the document text once to collect the offsets of every
``<!-- PAGE n -->`` marker and every heading, then uses :mod:`bisect` to find
the nearest marker and heading before each chunk's text — instead of
re-scanning from the start of the document for every chunk.
"""

from __future__ import annotations

import bisect
import json
import re

from splitter import SPLITTER_VERSION

_PAGE_RE = re.compile(r"<!-- PAGE (\d+) -->")
# A heading, or a line that opens or closes a code block.
_LINE_RE = re.compile(r"^(?:(?P<level>#{1,6})[ \t]+(?P<title>\S.*?)[ \t]*|[ ]{0,3}(?P<fence>```|~~~).*)$",
                      re.MULTILINE)
# Blank lines, page markers and headings a chunk may open with.
_LEAD_RE = re.compile(r"(?:\s+|<!-- PAGE \d+ -->|#{1,6}[ \t][^\n]*)*")

_LINK_RE = re.compile(r"\[([^\]]*)\]\([^)]*\)")
_STARS_RE = re.compile(r"\*{1,3}([^\s*](?:[^*]*[^\s*])?)\*{1,3}")
_UNDERSCORES_RE = re.compile(r"(?<!\w)_{1,3}([^\s_](?:.*?[^\s_])?)_{1,3}(?!\w)")
_CODE_RE = re.compile(r"`([^`]+)`")

# Headings kept in a section path, closest to the text.
MAX_PATH_LEVELS = 3
MAX_HEADING_CHARS = 200


def plain_heading(title: str) -> str:
    """A heading without Markdown emphasis, code marks and links."""
    title = title[:MAX_HEADING_CHARS]
    for pattern in (_LINK_RE, _STARS_RE, _UNDERSCORES_RE, _CODE_RE):
        title = pattern.sub(r"\1", title)
    return title.strip()


def _headings(text: str):
    """Yield (offset, level, title) of every heading outside code blocks."""
    lines = list(_LINE_RE.finditer(text))
    i = 0
    while i < len(lines):
        fence = lines[i].group("fence")
        if fence:
            close = next((j for j in range(i + 1, len(lines)) if lines[j].group("fence") == fence), None)
            if close is not None:
                i = close  # everything in between is code
        else:
            yield lines[i].start(), len(lines[i].group("level")), plain_heading(lines[i].group("title"))
        i += 1


class ProvenanceIndex:
    """Single-pass index of page markers and headings for chunk metadata."""

    def __init__(self, raw_text: str):
        self.text = raw_text
        self.page_offsets: list[int] = []
        self.page_numbers: list[int] = []
        self.heading_offsets: list[int] = []
        self.heading_paths: list[tuple[str, ...]] = []

        for match in _PAGE_RE.finditer(raw_text):
            self.page_offsets.append(match.start())
            self.page_numbers.append(int(match.group(1)))

        above: list[tuple[int, str]] = []  # the open headings, outermost first
        for offset, level, title in _headings(raw_text):
            if not title:
                continue
            while above and above[-1][0] >= level:
                above.pop()
            above.append((level, title))
            self.heading_offsets.append(offset)
            self.heading_paths.append(tuple(t for _, t in above))

    def metadata_for(self, start: int, end: int, header_chars: int = 0) -> str:
        """Derive page, section, and offset provenance for a chunk.

        A chunk belongs to the headings and page marker it opens with, else to
        the nearest ones before it; with several sections in it, to the one
        they are all part of. Uses binary search, so each chunk is resolved in
        O(log n) instead of O(document length). header_chars is the length of
        the table header repeated in front of the chunk's text.
        """
        metadata: dict[str, object] = {}
        body = max(_LEAD_RE.match(self.text, start, end).end(), start + 1)

        page = bisect.bisect_left(self.page_offsets, body) - 1
        if page >= 0:
            metadata["page"] = self.page_numbers[page]

        heading = bisect.bisect_left(self.heading_offsets, body) - 1
        if heading < 0 and self.heading_offsets and self.heading_offsets[0] < end:
            heading = 0  # text before the first heading, joined with its section
        if heading >= 0:
            path = self._shared_path(heading, end)[-MAX_PATH_LEVELS:]
            metadata["section"] = path[-1]
            if len(path) > 1:
                metadata["section_path"] = " > ".join(path)

        metadata["start"] = start
        metadata["end"] = end
        metadata["splitter"] = SPLITTER_VERSION
        if header_chars:
            metadata["header_chars"] = header_chars
        return json.dumps(metadata, ensure_ascii=False)

    def _shared_path(self, first: int, end: int) -> tuple[str, ...]:
        """The path that the sections with text from heading first up to end
        have in common, or the first one's when they share none."""
        shared = self.heading_paths[first]
        last = bisect.bisect_left(self.heading_offsets, end)
        for i in range(first + 1, last):
            stop = self.heading_offsets[i + 1] if i + 1 < last else end
            if _LEAD_RE.match(self.text, self.heading_offsets[i], stop).end() == stop:
                continue  # a heading without text of its own
            path = self.heading_paths[i]
            same = next((n for n, (a, b) in enumerate(zip(shared, path)) if a != b), min(len(shared), len(path)))
            if same == 0:
                return self.heading_paths[first]
            shared = shared[:same]
        return shared
