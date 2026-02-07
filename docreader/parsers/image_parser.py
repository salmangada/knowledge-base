import io
import logging

from .base import BaseParser

logger = logging.getLogger(__name__)


class ImageParser(BaseParser):
    """Parse images using PaddleOCR for text extraction."""

    def __init__(self):
        self._ocr = None

    def _get_ocr(self):
        if self._ocr is None:
            try:
                from paddleocr import PaddleOCR

                self._ocr = PaddleOCR(use_angle_cls=True, lang="en", show_log=False)
                logger.info("PaddleOCR initialized for image parsing")
            except ImportError:
                logger.error("PaddleOCR not installed. Cannot parse images.")
                raise
        return self._ocr

    def parse(self, file_content: bytes, file_name: str) -> str:
        import numpy as np
        from PIL import Image

        try:
            img = Image.open(io.BytesIO(file_content))
            img_array = np.array(img)

            ocr = self._get_ocr()
            result = ocr.ocr(img_array, cls=True)

            if not result or not result[0]:
                return ""

            lines = []
            for line in result[0]:
                if line[1] and line[1][0]:
                    text = line[1][0]
                    confidence = line[1][1]
                    if confidence > 0.5:  # Filter low-confidence results
                        lines.append(text)

            return "\n".join(lines)

        except Exception as e:
            logger.error(f"Image parsing failed: {e}")
            return ""
