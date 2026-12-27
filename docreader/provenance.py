"""Compute chunk page/section provenance in a single pass.

Scans the document text once to collect the offsets of every
``<!-- PAGE n -->`` marker and every heading, then uses :func:`bisect.bisect_right`
to find the nearest marker and heading before each chunk — instead of
re-scanning from the start of the document for every chunk.
"""

from __future__ import annotations

import bisect
import json
import re

_PAGE_RE = re.compile(r"<!-- PAGE (\d+) -->")
_HEADING_RE = re.compile(r"^#{1,6}\s+(.+?)\s*$", re.MULTILINE)


class ProvenanceIndex:
    """Single-pass index of page markers and headings for chunk metadata."""

    def __init__(self, raw_text: str):
        self.page_offsets: list[int] = []
        self.page_numbers: list[int] = []
        self.heading_offsets: list[int] = []
        self.heading_titles: list[str] = []

        for match in _PAGE_RE.finditer(raw_text):
            self.page_offsets.append(match.start())
            self.page_numbers.append(int(match.group(1)))

        for match in _HEADING_RE.finditer(raw_text):
            self.heading_offsets.append(match.start())
            self.heading_titles.append(match.group(1).strip())

    def metadata_for(self, start: int, end: int) -> str:
        """Derive page, section, and offset provenance for a chunk.

        Uses binary search to find the nearest page marker and heading at
        or before *start*, so each chunk is resolved in O(log n) instead of
        O(document length).
        """
        metadata: dict[str, object] = {}

        if self.page_offsets:
            idx = bisect.bisect_right(self.page_offsets, start) - 1
            if idx >= 0:
                metadata["page"] = self.page_numbers[idx]

        if self.heading_offsets:
            idx = bisect.bisect_right(self.heading_offsets, start) - 1
            if idx >= 0:
                section = self.heading_titles[idx]
                if section:
                    metadata["section"] = section

        metadata["start"] = start
        metadata["end"] = end
        return json.dumps(metadata, ensure_ascii=False) if metadata else "{}"
