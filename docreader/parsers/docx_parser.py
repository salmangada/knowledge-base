import io
import logging

from .base import BaseParser

logger = logging.getLogger(__name__)


class DocxParser(BaseParser):
    """Parse DOCX files using python-docx."""

    def parse(self, file_content: bytes, file_name: str) -> str:
        from docx import Document

        doc = Document(io.BytesIO(file_content))
        parts = []

        for para in doc.paragraphs:
            text = para.text.strip()
            if not text:
                continue

            # Apply heading formatting
            if para.style and para.style.name.startswith("Heading"):
                level = para.style.name.replace("Heading ", "")
                try:
                    level = int(level)
                    text = "#" * level + " " + text
                except ValueError:
                    pass

            parts.append(text)

        # Extract tables
        for table in doc.tables:
            table_text = self._table_to_text(table)
            if table_text:
                parts.append(table_text)

        return "\n\n".join(parts)

    def _table_to_text(self, table) -> str:
        """Convert DOCX table to markdown format."""
        rows = []
        for row in table.rows:
            cells = [cell.text.strip() for cell in row.cells]
            rows.append("| " + " | ".join(cells) + " |")

        if len(rows) > 1:
            num_cols = len(table.rows[0].cells)
            header_sep = "| " + " | ".join(["---"] * num_cols) + " |"
            rows.insert(1, header_sep)

        return "\n".join(rows)
