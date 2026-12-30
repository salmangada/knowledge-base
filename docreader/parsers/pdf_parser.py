import io
import logging
import multiprocessing
import os
import tempfile
import threading
from concurrent.futures import ProcessPoolExecutor
from typing import Optional

import parse_stats as stats
import pdf_pages
from .base import BaseParser
from .markitdown_parser import MarkItDownParser
from .pdf_cleanup import clean_pdf_text

logger = logging.getLogger(__name__)

_ocr_engine = None

# A page with at least this much text in its text layer is not OCR'd.
MIN_TEXT_LAYER_CHARS = pdf_pages.MIN_TEXT_LAYER_CHARS

# A text-layer parser's result is accepted when it has at least this many
# characters; less (a scan with only a page number, say) falls through to the
# next parser and finally to OCR.
MIN_DOCUMENT_CHARS = 100


# Parallel page reading: PDF_PAGE_WORKERS worker processes (default min(4, cores);
# 0 or 1 reads in-process), each with PDF_WORKER_THREADS layout threads (default cores / workers).
PARALLEL_MIN_PAGES = 16  # smaller PDFs are read in process: workers cost a start-up
PAGES_PER_TASK = 8       # consecutive pages one worker reads at a time


def _env_int(name: str, default: int) -> int:
    try:
        return int(os.environ.get(name, "").strip() or default)
    except ValueError:
        return default


def page_workers() -> int:
    return max(_env_int("PDF_PAGE_WORKERS", min(4, os.cpu_count() or 1)), 1)


def worker_threads(workers: int) -> int:
    return max(_env_int("PDF_WORKER_THREADS", (os.cpu_count() or 1) // max(workers, 1)), 1)


_pool: Optional[ProcessPoolExecutor] = None
_pool_size = 0
_pool_lock = threading.Lock()


def _get_pool(workers: int) -> ProcessPoolExecutor:
    """The shared page-worker pool, started on first use. Workers are
    spawned, not forked: forking a process that runs gRPC threads is unsafe."""
    global _pool, _pool_size
    with _pool_lock:
        if _pool is None or _pool_size != workers:
            if _pool is not None:
                _pool.shutdown(wait=False, cancel_futures=True)
            _pool = ProcessPoolExecutor(
                max_workers=workers,
                mp_context=multiprocessing.get_context("spawn"),
                initializer=pdf_pages.init_worker,
                initargs=(worker_threads(workers),),
            )
            _pool_size = workers
            logger.info(f"PDF page workers: {workers} processes x {worker_threads(workers)} threads")
        return _pool


def _drop_pool() -> None:
    """Discard a broken pool (a worker died); the next PDF starts a new one."""
    global _pool, _pool_size
    with _pool_lock:
        if _pool is not None:
            _pool.shutdown(wait=False, cancel_futures=True)
        _pool, _pool_size = None, 0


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
    multi-column layouts, and reading order. PDFs of PARALLEL_MIN_PAGES or
    more are read by the page-worker pool; if the pool fails, the pages are
    read in process instead.
    """

    def parse(self, file_content: bytes, file_name: str) -> str:
        import pymupdf

        logger.info(f"Parsing {file_name} via pymupdf4llm ({len(file_content)} bytes)")

        doc = pymupdf.open(stream=file_content, filetype="pdf")
        try:
            page_count = doc.page_count
            workers = page_workers()
            pages = None
            if workers > 1 and page_count >= PARALLEL_MIN_PAGES:
                try:
                    pages = self._read_in_workers(file_content, page_count, workers)
                except Exception as e:
                    logger.warning(f"Page workers failed for {file_name}, reading in process: {e}")
                    _drop_pool()
            if pages is None:
                workers = 1
                pages = [pdf_pages.page_markdown(doc, n) for n in range(page_count)]
        finally:
            doc.close()

        ocr_pages = sum(1 for _, _, ocr in pages if ocr)
        result = "\n\n".join(
            f"<!-- PAGE {n + 1} -->\n\n{text}" for n, text, _ in pages if text
        )
        stats.record(parser="pymupdf4llm", pages=page_count, ocr_pages=ocr_pages, processes=workers)
        logger.info(
            f"pymupdf4llm extracted {len(result)} chars from {file_name}: {page_count} pages, "
            f"{workers} process(es), {ocr_pages} page(s) without a text layer sent to OCR"
        )
        return result

    def _read_in_workers(self, file_content: bytes, page_count: int, workers: int):
        """Read all pages with the worker pool, in page order. The PDF goes to
        a temporary file once, rather than to every worker task."""
        pool = _get_pool(workers)
        with tempfile.NamedTemporaryFile(suffix=".pdf") as tmp:
            tmp.write(file_content)
            tmp.flush()
            runs = [list(range(i, min(i + PAGES_PER_TASK, page_count)))
                    for i in range(0, page_count, PAGES_PER_TASK)]
            futures = [pool.submit(pdf_pages.read_pages, tmp.name, run) for run in runs]
            pages = []
            for f in futures:
                pages.extend(f.result())
        return pages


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
                    stats.record(parser="MinerU")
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
                if name != "pymupdf4llm":  # pymupdf4llm records its own pages
                    stats.record(parser=name, pages=0, ocr_pages=0, processes=1)
                return result
            if text:
                partial.append(result)
                logger.info(f"{name} extracted only {len(text)} chars from {file_name}")

        # 4. OCR, for scanned PDFs (no GPU required).
        logger.info(f"Too little text in {file_name}; trying OCR for a possible scanned PDF")
        try:
            result = self._parse_scanned_pdf(file_content, file_name)
            if result and result.strip():
                stats.record(parser="OCR", processes=1)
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
        stats.record(pages=doc.page_count, ocr_pages=doc.page_count)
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
