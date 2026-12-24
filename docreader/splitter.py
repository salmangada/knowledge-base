import re
import logging
from typing import List, Tuple

logger = logging.getLogger(__name__)

# Regex to detect a markdown heading line
_HEADING_RE = re.compile(r"^#{1,6}\s+\S", re.MULTILINE)


class TextSplitter:
    """Structure-aware text splitter that preserves markdown formatting.

    Protects tables, code blocks, math formulas, images/links, and headings
    from being split across chunks. Headings are always kept with the
    content that follows them.
    """

    def __init__(
        self,
        chunk_size: int = 512,
        chunk_overlap: int = 50,
        separators: List[str] = None,
    ):
        self.chunk_size = chunk_size
        self.chunk_overlap = chunk_overlap
        self.separators = separators or ["\n\n", "\n", ". ", " "]

        # Patterns for structures that must not be split
        self._protected_patterns = [
            # Markdown headings together with the paragraph that follows
            # (heading line + optional blank line + following non-empty lines until next blank line or heading)
            r"(?m)^#{1,6}\s+.+(?:\n(?!#{1,6}\s|\n).*)*",
            # Markdown tables: header row + separator row + data rows
            r"(?m)(^\|.*\|[ \t]*\r?\n(?:[ \t]*\r?\n)?^\|\s*:?--+.*\r?\n(?:^\|.*\|\r?\n?)*)",
            # Fenced code blocks
            r"```[\s\S]*?```",
            # Math blocks
            r"\$\$[\s\S]*?\$\$",
            # Images and links
            r"!\[.*?\]\(.*?\)|\[.*?\]\(.*?\)",
        ]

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

        text = text.strip()
        text = re.sub(r"\n{3,}", "\n\n", text)

        units = self._split_into_units(text)
        chunks = self._build_chunks(units)

        return text, [c for c in chunks if c[0].strip()]

    def _split_into_units(self, text: str) -> List[Tuple[str, int]]:
        """Split text into units, keeping protected structures intact.

        Protected structures (tables, code blocks, headings with their content,
        math, images) are kept as single indivisible units. Everything else is
        split by separators. Each unit comes with its start offset; together
        the units cover text exactly, in order.
        """

        # Find all protected ranges
        protected_ranges: List[Tuple[int, int]] = []
        for pattern in self._protected_patterns:
            for match in re.finditer(pattern, text):
                if match.group(0).strip():
                    protected_ranges.append((match.start(), match.end()))

        # Sort by start position
        protected_ranges.sort(key=lambda x: x[0])

        # Merge overlapping ranges
        if protected_ranges:
            merged = []
            cur_start, cur_end = protected_ranges[0]
            for next_start, next_end in protected_ranges[1:]:
                if next_start <= cur_end:
                    cur_end = max(cur_end, next_end)
                else:
                    merged.append((cur_start, cur_end))
                    cur_start, cur_end = next_start, next_end
            merged.append((cur_start, cur_end))
            protected_ranges = merged

        # Build separator regex that preserves separators as separate units
        separator_pattern = f"({'|'.join(re.escape(s) for s in self.separators)})"

        units: List[Tuple[str, int]] = []
        last_end = 0

        def add_split(begin: int, end: int):
            offset = begin
            for segment in re.split(separator_pattern, text[begin:end]):
                if segment:
                    units.append((segment, offset))
                    offset += len(segment)

        for start, end in protected_ranges:
            # Split non-protected text before this range
            if start > last_end:
                add_split(last_end, start)

            # Add the protected block as one indivisible unit
            units.append((text[start:end], start))
            last_end = end

        # Handle text after the last protected range
        if last_end < len(text):
            add_split(last_end, len(text))

        return units

    def _build_chunks(self, units: List[Tuple[str, int]]) -> List[Tuple[str, int, int]]:
        """Build chunks from units, respecting chunk_size and overlap.

        Never starts a new chunk with a separator. If a heading unit would
        end up at the tail of a chunk, it's pushed to the next chunk so it
        stays with its content. A chunk is always a run of consecutive units,
        so its offsets are its first unit's start plus its length.
        """
        if not units:
            return []

        def finish(parts: List[Tuple[str, int]]) -> Tuple[str, int, int]:
            chunk_text = "".join(u for u, _ in parts)
            start = parts[0][1]
            return chunk_text, start, start + len(chunk_text)

        chunks = []
        current_chunk: List[Tuple[str, int]] = []
        current_size = 0

        for entry in units:
            unit = entry[0]
            unit_size = len(unit)

            # If adding this unit exceeds chunk_size, finalize current chunk
            if current_size + unit_size > self.chunk_size and current_chunk:
                # Before finalizing: if the last unit in current_chunk is a heading,
                # pop it and push it to the next chunk so the heading stays with its content
                heading_carry = []
                while current_chunk and _HEADING_RE.match(current_chunk[-1][0]):
                    heading_carry.insert(0, current_chunk.pop())

                if current_chunk:
                    chunks.append(finish(current_chunk))

                    # Calculate overlap from complete units at end of chunk
                    if self.chunk_overlap > 0:
                        overlap_units = []
                        overlap_size = 0
                        for u in reversed(current_chunk):
                            if overlap_size + len(u[0]) > self.chunk_overlap:
                                break
                            overlap_units.insert(0, u)
                            overlap_size += len(u[0])

                        # Remove leading separator-only units from overlap
                        start_idx = 0
                        for i, u in enumerate(overlap_units):
                            if all(c in self.separators for c in u[0]):
                                start_idx = i + 1
                            else:
                                break

                        current_chunk = overlap_units[start_idx:] + heading_carry
                        current_size = sum(len(u[0]) for u in current_chunk)
                    else:
                        current_chunk = heading_carry
                        current_size = sum(len(u[0]) for u in heading_carry)
                else:
                    # Only headings were in the chunk, just carry them forward
                    current_chunk = heading_carry
                    current_size = sum(len(u[0]) for u in heading_carry)

            current_chunk.append(entry)
            current_size += unit_size

        # Add the last chunk
        if current_chunk:
            chunks.append(finish(current_chunk))

        return chunks

