import re
from typing import List


class TextSplitter:
    """Recursive character text splitter with configurable chunk size and overlap."""

    def __init__(
        self,
        chunk_size: int = 512,
        chunk_overlap: int = 50,
        separators: List[str] = None,
    ):
        self.chunk_size = chunk_size
        self.chunk_overlap = chunk_overlap
        self.separators = separators or ["\n\n", "\n", ". ", " ", ""]

    def split(self, text: str) -> List[str]:
        if not text:
            return []

        # Clean up text
        text = text.strip()
        text = re.sub(r"\n{3,}", "\n\n", text)

        chunks = self._recursive_split(text, self.separators)

        # Merge small chunks
        merged = self._merge_chunks(chunks)

        return merged

    def _recursive_split(self, text: str, separators: List[str]) -> List[str]:
        if len(text) <= self.chunk_size:
            return [text] if text.strip() else []

        # Find the best separator
        separator = separators[-1]
        for sep in separators:
            if sep in text:
                separator = sep
                break

        splits = text.split(separator) if separator else list(text)

        chunks = []
        current = ""
        for split in splits:
            piece = split if not separator else split + separator
            if len(current) + len(piece) <= self.chunk_size:
                current += piece
            else:
                if current.strip():
                    chunks.append(current.strip())
                if len(piece) > self.chunk_size and len(separators) > 1:
                    sub_chunks = self._recursive_split(
                        piece, separators[1:]
                    )
                    chunks.extend(sub_chunks)
                    current = ""
                else:
                    current = piece

        if current.strip():
            chunks.append(current.strip())

        return chunks

    def _merge_chunks(self, chunks: List[str]) -> List[str]:
        if not chunks:
            return []

        merged = []
        for chunk in chunks:
            if not chunk.strip():
                continue

            if (
                merged
                and len(merged[-1]) + len(chunk) <= self.chunk_size
                and len(merged[-1]) < self.chunk_size // 2
            ):
                merged[-1] = merged[-1] + "\n" + chunk
            else:
                # Add overlap from previous chunk
                if merged and self.chunk_overlap > 0:
                    prev = merged[-1]
                    overlap_text = prev[-self.chunk_overlap :]
                    # Only add overlap if it starts at a word boundary
                    space_idx = overlap_text.find(" ")
                    if space_idx > 0:
                        overlap_text = overlap_text[space_idx + 1 :]
                    if overlap_text:
                        chunk = overlap_text + " " + chunk
                merged.append(chunk.strip())

        return merged
