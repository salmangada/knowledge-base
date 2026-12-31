import csv
import io
import logging

from .base import BaseParser
from .markitdown_parser import MarkItDownParser

logger = logging.getLogger(__name__)


class ExcelParser(BaseParser):
    """Parse Excel (XLSX/XLS) and CSV files: MarkItDown (primary) -> openpyxl/csv (fallback)."""

    def __init__(self):
        self._markitdown_xlsx = MarkItDownParser(file_type="xlsx")

    def parse(self, file_content: bytes, file_name: str) -> str:
        if file_name.lower().endswith(".csv"):
            return self._parse_csv(file_content)

        # 1. Try MarkItDown for Excel files
        try:
            ext = "xlsx" if file_name.lower().endswith(".xlsx") else "xls"
            markitdown = MarkItDownParser(file_type=ext)
            result = markitdown.parse(file_content, file_name)
            if result and result.strip():
                return result
        except Exception as e:
            logger.warning(f"MarkItDown failed for {file_name}, falling back to openpyxl: {e}")

        # 2. Fallback to openpyxl
        return self._parse_excel(file_content)

    def _parse_excel(self, file_content: bytes) -> str:
        from openpyxl import load_workbook

        wb = load_workbook(io.BytesIO(file_content), read_only=True, data_only=True)
        parts = []

        for sheet_name in wb.sheetnames:
            ws = wb[sheet_name]
            parts.append(f"## Sheet: {sheet_name}\n")

            rows = []
            for row in ws.iter_rows(values_only=True):
                cells = ["" if cell is None else str(cell).strip() for cell in row]
                if any(cells):
                    rows.append("| " + " | ".join(cells) + " |")

            if rows:
                num_cols = len(rows[0].split("|")) - 2
                header_sep = "| " + " | ".join(["---"] * max(1, num_cols)) + " |"
                rows.insert(1, header_sep)
                parts.append("\n".join(rows))

        wb.close()
        return "\n\n".join(parts)

    def _parse_csv(self, file_content: bytes) -> str:
        text = file_content.decode("utf-8", errors="replace")
        reader = csv.reader(io.StringIO(text))

        rows = []
        for row in reader:
            cells = [cell.strip() for cell in row]
            if any(cells):
                rows.append("| " + " | ".join(cells) + " |")

        if rows:
            num_cols = len(rows[0].split("|")) - 2
            header_sep = "| " + " | ".join(["---"] * max(1, num_cols)) + " |"
            rows.insert(1, header_sep)

        return "\n".join(rows)
