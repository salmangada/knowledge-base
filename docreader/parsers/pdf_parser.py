import io
import logging
import os
from typing import Optional

from .base import BaseParser
from .markitdown_parser import MarkItDownParser

logger = logging.getLogger(__name__)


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
        md_text = pymupdf4llm.to_markdown(doc)
        doc.close()

        # Remove pymupdf4llm suggestion line if present
        if md_text.startswith("Consider using the pymupdf_layout"):
            md_text = md_text.split("\n", 1)[-1].lstrip()

        logger.info(f"pymupdf4llm extracted {len(md_text)} chars from {file_name}")
        return md_text


class PDFParser(BaseParser):
    """PDF parser with fallback chain: MinerU (GPU) -> pymupdf4llm (CPU) -> MarkItDown.

    pymupdf4llm produces proper markdown with headings, bold, italic, links, and
    structure for PDFs. MarkItDown's PDF output is plain text without formatting,
    so it's only used as a last resort.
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
        # 1. Try MinerU first if available (best quality, needs GPU)
        mineru = self._get_mineru()
        if mineru:
            try:
                result = mineru.parse(file_content, file_name)
                if result and result.strip():
                    return result
            except Exception as e:
                logger.warning(f"MinerU parsing failed for {file_name}: {e}")

        # 2. Try pymupdf4llm (good markdown with headings/bold/italic/links)
        try:
            result = self._pymupdf.parse(file_content, file_name)
            if result and result.strip():
                return result
        except Exception as e:
            logger.warning(f"pymupdf4llm parsing failed for {file_name}: {e}")

        # 3. Fallback to MarkItDown (plain text, last resort for PDFs)
        return self._markitdown.parse(file_content, file_name)
