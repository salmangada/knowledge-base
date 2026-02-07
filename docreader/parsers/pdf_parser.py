import io
import logging

from .base import BaseParser

logger = logging.getLogger(__name__)


class PDFParser(BaseParser):
    """Parse PDF files using pdfplumber with OCR fallback."""

    def __init__(self):
        self._ocr = None

    def _get_ocr(self):
        if self._ocr is None:
            try:
                from paddleocr import PaddleOCR

                self._ocr = PaddleOCR(use_angle_cls=True, lang="en", show_log=False)
                logger.info("PaddleOCR initialized")
            except ImportError:
                logger.warning("PaddleOCR not available, OCR fallback disabled")
        return self._ocr

    def parse(self, file_content: bytes, file_name: str) -> str:
        import pdfplumber

        text_parts = []

        with pdfplumber.open(io.BytesIO(file_content)) as pdf:
            for i, page in enumerate(pdf.pages):
                # Try text extraction first
                text = page.extract_text()

                if text and text.strip():
                    text_parts.append(text)
                else:
                    # Fallback to OCR for image-heavy pages
                    ocr_text = self._ocr_page(page)
                    if ocr_text:
                        text_parts.append(ocr_text)

                # Also extract tables
                tables = page.extract_tables()
                for table in tables:
                    table_text = self._table_to_text(table)
                    if table_text:
                        text_parts.append(table_text)

        return "\n\n".join(text_parts)

    def _ocr_page(self, page) -> str:
        """Use PaddleOCR to extract text from a page image."""
        ocr = self._get_ocr()
        if ocr is None:
            return ""

        try:
            # Convert page to image
            img = page.to_image(resolution=300)
            img_bytes = io.BytesIO()
            img.save(img_bytes, format="PNG")
            img_bytes.seek(0)

            # Run OCR
            import numpy as np
            from PIL import Image

            pil_img = Image.open(img_bytes)
            img_array = np.array(pil_img)
            result = ocr.ocr(img_array, cls=True)

            if not result or not result[0]:
                return ""

            lines = []
            for line in result[0]:
                if line[1] and line[1][0]:
                    lines.append(line[1][0])

            return "\n".join(lines)

        except Exception as e:
            logger.warning(f"OCR failed for page: {e}")
            return ""

    def _table_to_text(self, table) -> str:
        """Convert extracted table to markdown format."""
        if not table:
            return ""

        rows = []
        for row in table:
            cells = [str(cell or "").strip() for cell in row]
            rows.append("| " + " | ".join(cells) + " |")

        if len(rows) > 1:
            header_sep = "| " + " | ".join(["---"] * len(table[0])) + " |"
            rows.insert(1, header_sep)

        return "\n".join(rows)
