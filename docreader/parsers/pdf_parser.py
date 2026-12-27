import io
import logging
import os
from typing import Optional

from .base import BaseParser
from .markitdown_parser import MarkItDownParser
from .pdf_cleanup import clean_pdf_text

logger = logging.getLogger(__name__)

_ocr_engine = None

# A page with at least this much text in its text layer is not OCR'd.
MIN_TEXT_LAYER_CHARS = 20

# A text-layer parser's result is accepted when it has at least this many
# characters; less (a scan with only a page number, say) falls through to the
# next parser and finally to OCR.
MIN_DOCUMENT_CHARS = 100


def _get_ocr_engine():
    global _ocr_engine
    if _ocr_engine is None:
        from rapidocr_onnxruntime import RapidOCR

        _ocr_engine = RapidOCR()
        logger.info("RapidOCR initialized for scanned PDF fallback")
    return _ocr_engine


class MinerUPDFParser(BaseParser):
    """Parse PDFs via MinerU API service (requires GPU)."""

    def __init__(self):
        self.endpoint = os.environ.get("MINERU_ENDPOINT", "").rstrip("/")
        self.available = self._ping() if self.endpoint else False

    def _ping(self) -> bool:
        try:
            import requests
            resp = requests.get(f"{self.endpoint}/docs", timeout=5, allow_redirects=True)
            resp.raise_for_status()
            logger.info(f"MinerU API available at {self.endpoint}")
            return True
        except Exception as e:
            logger.info(f"MinerU API not available: {e}")
            return False

    def parse(self, file_content: bytes, file_name: str) -> str:
        if not self.available:
            raise RuntimeError("MinerU API not available")

        import requests
        import markdownify

        logger.info(f"Parsing {file_name} via MinerU API ({len(file_content)} bytes)")

        response = requests.post(
            url=f"{self.endpoint}/file_parse",
            data={
                "return_md": True,
                "return_images": True,
                "lang_list": ["en"],
                "table_enable": True,
                "formula_enable": True,
                "parse_method": "auto",
                "start_page_id": 0,
                "end_page_id": 99999,
                "backend": "pipeline",
                "response_format_zip": False,
                "return_middle_json": False,
                "return_model_output": False,
                "return_content_list": False,
            },
            files={"files": file_content},
            timeout=600,
        )
        response.raise_for_status()

        result = response.json()
        # Handle different response formats
        if "results" in result:
            md_content = result["results"]["files"]["md_content"]
        elif "md_content" in result:
            md_content = result["md_content"]
        else:
            raise ValueError(f"Unexpected MinerU response format: {list(result.keys())}")

        # Convert any HTML tables to markdown
        md_content = markdownify.markdownify(md_content)

        logger.info(f"MinerU extracted {len(md_content)} chars from {file_name}")
        return md_content


class PyMuPDFParser(BaseParser):
    """Parse PDFs via pymupdf4llm (CPU-only, no GPU needed).

    Preserves document formatting: headings, tables, bold/italic, lists,
    multi-column layouts, and reading order.
    """

    def parse(self, file_content: bytes, file_name: str) -> str:
        import pymupdf4llm
        import pymupdf

        logger.info(f"Parsing {file_name} via pymupdf4llm ({len(file_content)} bytes)")

        doc = pymupdf.open(stream=file_content, filetype="pdf")
        page_texts = []
        ocr_pages = 0
        try:
            for page in doc:
                # pymupdf4llm OCRs every page that has images, even when the
                # page already carries a text layer. That OCR changes nothing
                # in the output but makes a 300-page book take minutes, so it
                # only runs for pages with no extractable text (scans).
                has_text = len(page.get_text("text").strip()) >= MIN_TEXT_LAYER_CHARS
                if not has_text:
                    ocr_pages += 1
                md_text = pymupdf4llm.to_markdown(
                    doc, pages=[page.number], use_ocr=not has_text
                )
                # Remove pymupdf4llm suggestion line if present
                if md_text.startswith("Consider using the pymupdf_layout"):
                    md_text = md_text.split("\n", 1)[-1].lstrip()
                if md_text.strip():
                    page_texts.append(
                        f"<!-- PAGE {page.number + 1} -->\n\n{md_text.strip()}"
                    )
        finally:
            doc.close()

        result = "\n\n".join(page_texts)
        logger.info(
            f"pymupdf4llm extracted {len(result)} chars from {file_name} "
            f"({ocr_pages} page(s) without a text layer sent to OCR)"
        )
        return result


class PDFParser(BaseParser):
    """PDF parser with fallback chain:
    MinerU (GPU) -> pymupdf4llm (CPU) -> MarkItDown -> RapidOCR (scanned).

    The text-layer parsers run first, best output first: pymupdf4llm keeps
    headings, tables and page markers; MarkItDown is plain text without page
    markers, but reads some PDFs pymupdf4llm cannot. OCR is the slowest, so
    it runs only when neither found enough text (image-only, scanned PDFs).
    If every step comes up short, the longest partial result is returned.
    """

    def __init__(self):
        self._mineru: Optional[MinerUPDFParser] = None
        self._pymupdf = PyMuPDFParser()
        self._markitdown = MarkItDownParser(file_type="pdf")
        self._mineru_checked = False

    def _get_mineru(self) -> Optional[MinerUPDFParser]:
        if not self._mineru_checked:
            self._mineru_checked = True
            endpoint = os.environ.get("MINERU_ENDPOINT", "")
            if endpoint:
                parser = MinerUPDFParser()
                if parser.available:
                    self._mineru = parser
        return self._mineru

    def parse(self, file_content: bytes, file_name: str) -> str:
        # Running headers, page numbers and tables split by a page break are
        # page furniture: removed or joined before the text is chunked.
        return clean_pdf_text(self._parse_chain(file_content, file_name))

    def _parse_chain(self, file_content: bytes, file_name: str) -> str:
        # 1. MinerU, if configured (best quality, needs a GPU).
        mineru = self._get_mineru()
        if mineru:
            try:
                result = mineru.parse(file_content, file_name)
                if result and result.strip():
                    return result
            except Exception as e:
                logger.warning(f"MinerU parsing failed for {file_name}: {e}")

        # 2-3. Text-layer parsers, best markdown first.
        partial = []
        for name, parser in (("pymupdf4llm", self._pymupdf),
                             ("MarkItDown", self._markitdown)):
            try:
                result = parser.parse(file_content, file_name)
            except Exception as e:
                logger.warning(f"{name} parsing failed for {file_name}: {e}")
                continue
            text = (result or "").strip()
            if len(text) >= MIN_DOCUMENT_CHARS:
                return result
            if text:
                partial.append(result)
                logger.info(f"{name} extracted only {len(text)} chars from {file_name}")

        # 4. OCR, for scanned PDFs (no GPU required).
        logger.info(f"Too little text in {file_name}; trying OCR for a possible scanned PDF")
        try:
            result = self._parse_scanned_pdf(file_content, file_name)
            if result and result.strip():
                return result
        except Exception as e:
            logger.warning(f"Scanned PDF OCR failed for {file_name}: {e}")

        # Nothing found enough text: keep the most we have ("" fails the parse).
        return max(partial, key=lambda r: len(r.strip()), default="")

    def _parse_scanned_pdf(self, file_content: bytes, file_name: str) -> str:
        import numpy as np
        import pymupdf

        logger.info(f"OCR parsing {file_name} as a scanned PDF")

        doc = pymupdf.open(stream=file_content, filetype="pdf")
        page_texts = []
        try:
            engine = _get_ocr_engine()
            for page in doc:
                try:
                    pix = page.get_pixmap(dpi=180)
                    img = np.frombuffer(
                        pix.samples, dtype=np.uint8
                    ).reshape(pix.height, pix.width, pix.n)
                    if pix.n == 4:
                        img = img[:, :, :3]

                    result, _ = engine(img)
                    if not result:
                        continue

                    lines = []
                    for line in result:
                        if len(line) >= 2 and line[1]:
                            score = float(line[2]) if len(line) >= 3 and line[2] is not None else 1.0
                            if score > 0.5:
                                lines.append(line[1])
                    if lines:
                        page_texts.append(
                            f"<!-- PAGE {page.number + 1} -->\n\n" + "\n".join(lines)
                        )
                except Exception as e:
                    logger.warning(f"OCR failed for a page of {file_name}: {e}")
                    continue
        finally:
            doc.close()

        return "\n\n".join(page_texts)
