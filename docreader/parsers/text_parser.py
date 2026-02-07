import logging

from .base import BaseParser

logger = logging.getLogger(__name__)


class TextParser(BaseParser):
    """Parse plain text and markdown files."""

    def parse(self, file_content: bytes, file_name: str) -> str:
        # Try common encodings
        for encoding in ["utf-8", "utf-8-sig", "latin-1", "cp1252"]:
            try:
                return file_content.decode(encoding)
            except (UnicodeDecodeError, ValueError):
                continue

        # Last resort
        return file_content.decode("utf-8", errors="replace")
