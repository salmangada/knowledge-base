import io
import logging

from cleanup import name_table_columns
from .base import BaseParser
from .markitdown_parser import MarkItDownParser

logger = logging.getLogger(__name__)


class DocxParser(BaseParser):
    """Parse DOCX files: MarkItDown (primary) -> python-docx (fallback)."""

    def __init__(self):
        self._markitdown = MarkItDownParser(file_type="docx")

    def parse(self, file_content: bytes, file_name: str) -> str:
        # 1. Try MarkItDown (preserves bold/italic/tables/headings/lists natively)
        try:
            result = self._markitdown.parse(file_content, file_name)
            if result and result.strip():
                return name_table_columns(result)
        except Exception as e:
            logger.warning(f"MarkItDown failed for {file_name}, falling back to python-docx: {e}")

        # 2. Fallback to manual python-docx parsing
        return self._parse_with_python_docx(file_content, file_name)

    def _parse_with_python_docx(self, file_content: bytes, file_name: str) -> str:
        from docx import Document
        from docx.oxml.ns import qn

        logger.info(f"Parsing {file_name} via python-docx fallback ({len(file_content)} bytes)")

        doc = Document(io.BytesIO(file_content))
        parts = []

        for para in doc.paragraphs:
            text = self._render_paragraph(para)
            if not text.strip():
                continue

            if para.style and para.style.name.startswith("Heading"):
                level_str = para.style.name.replace("Heading ", "")
                try:
                    level = int(level_str)
                    text = "#" * level + " " + text
                except ValueError:
                    pass
            elif self._is_list_item(para):
                numPr = para._element.find(qn("w:pPr"))
                if numPr is not None and numPr.find(qn("w:numPr")) is not None:
                    text = "- " + text

            parts.append(text)

        for table in doc.tables:
            table_text = self._table_to_text(table)
            if table_text:
                parts.append(table_text)

        return "\n\n".join(parts)

    def _render_paragraph(self, para) -> str:
        pieces = []
        for run in para.runs:
            text = run.text
            if not text:
                continue
            if run.bold and run.italic:
                text = f"***{text}***"
            elif run.bold:
                text = f"**{text}**"
            elif run.italic:
                text = f"*{text}*"
            pieces.append(text)
        return "".join(pieces)

    def _is_list_item(self, para) -> bool:
        from docx.oxml.ns import qn
        pPr = para._element.find(qn("w:pPr"))
        if pPr is not None:
            return pPr.find(qn("w:numPr")) is not None
        return False

    def _table_to_text(self, table) -> str:
        rows = []
        for row in table.rows:
            cells = [cell.text.strip() for cell in row.cells]
            rows.append("| " + " | ".join(cells) + " |")

        if len(rows) > 1:
            num_cols = len(table.rows[0].cells)
            header_sep = "| " + " | ".join(["---"] * num_cols) + " |"
            rows.insert(1, header_sep)

        return "\n".join(rows)
