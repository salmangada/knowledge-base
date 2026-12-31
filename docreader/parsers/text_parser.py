from text_files import decode_text
from .base import BaseParser


class TextParser(BaseParser):
    """Parse plain text and markdown files."""

    def parse(self, file_content: bytes, file_name: str) -> str:
        return decode_text(file_content)
