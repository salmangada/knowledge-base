import io
import logging

from .base import BaseParser

logger = logging.getLogger(__name__)


class ImageParser(BaseParser):
    """Parse images using RapidOCR for text extraction.

    RapidOCR runs on ONNX Runtime and is CPU-friendly, so image parsing works
    without a GPU and keeps the container image much smaller than PaddleOCR.
    """

    def __init__(self):
        self._ocr = None

    def _get_ocr(self):
        if self._ocr is None:
            try:
                from rapidocr_onnxruntime import RapidOCR

                self._ocr = RapidOCR()
                logger.info("RapidOCR initialized for image parsing")
            except ImportError:
                logger.error("RapidOCR not installed. Cannot parse images.")
                raise
        return self._ocr

    def parse(self, file_content: bytes, file_name: str) -> str:
        import numpy as np
        from PIL import Image

        try:
            img = Image.open(io.BytesIO(file_content))
            img = img.convert("RGB")
            img_array = np.array(img)

            ocr = self._get_ocr()
            result, _ = ocr(img_array)

            if not result:
                return ""

            lines = []
            for line in result:
                # RapidOCR returns [box, text, score] per detected line.
                if len(line) >= 3 and line[1]:
                    text = line[1]
                    confidence = float(line[2]) if line[2] is not None else 1.0
                    if confidence > 0.5:  # Filter low-confidence results
                        lines.append(text)

            return "\n".join(lines)

        except Exception as e:
            logger.error(f"Image parsing failed: {e}")
            return ""
