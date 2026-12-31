import io
import logging

from sheets import csv_markdown, rows_markdown
from text_files import decode_text
from .base import BaseParser

logger = logging.getLogger(__name__)


class ExcelParser(BaseParser):
    """Parse Excel workbooks (XLSX/XLS) and CSV files into Markdown tables."""

    def parse(self, file_content: bytes, file_name: str) -> str:
        if file_name.lower().endswith(".csv"):
            return csv_markdown(decode_text(file_content))
        return self._parse_workbook(file_content, file_name)

    def _parse_workbook(self, file_content: bytes, file_name: str) -> str:
        import pandas  # installed with markitdown[xls,xlsx]

        # Cells as they are: "NA" stays text and no row is taken as a header.
        sheets = pandas.read_excel(io.BytesIO(file_content), sheet_name=None, header=None,
                                   dtype=object, keep_default_na=False, na_values=[])
        logger.info(f"Read {len(sheets)} sheet(s) from {file_name}")
        parts = []
        for name, frame in sheets.items():
            table = rows_markdown(frame.itertuples(index=False, name=None))
            if table:
                parts.append(f"## {name}\n\n{table}")
        return "\n\n".join(parts)
