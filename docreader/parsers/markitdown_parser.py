import io
import logging

from .base import BaseParser

logger = logging.getLogger(__name__)


class MarkItDownParser(BaseParser):
    """Parse documents using Microsoft's MarkItDown library.

    Supports PDF, DOCX, XLSX, XLS, PPTX, HTML, CSV, and more.
    Preserves headings, tables, lists, bold/italic, links as proper markdown.
    """

    def __init__(self, file_type: str = ""):
        self.file_type = file_type

    def parse(self, file_content: bytes, file_name: str) -> str:
        from markitdown import MarkItDown

        ext = self.file_type
        if not ext and "." in file_name:
            ext = file_name.rsplit(".", 1)[-1]
        if ext and not ext.startswith("."):
            ext = "." + ext

        logger.info(f"Parsing {file_name} via MarkItDown (ext={ext}, {len(file_content)} bytes)")

        md = MarkItDown()
        result = md.convert(
            io.BytesIO(file_content),
            file_extension=ext,
            keep_data_uris=True,
        )

        text = result.text_content or ""
        logger.info(f"MarkItDown extracted {len(text)} chars from {file_name}")
        return text
