"""Reading PDF pages to markdown, in the server or in a page-worker process.

Worker processes are spawned and import these functions by module name, so
they live in this top-level module rather than in the parsers package
(which tests load under another name).
"""
from typing import List, Tuple

# A page with at least this much text in its text layer is not OCR'd.
MIN_TEXT_LAYER_CHARS = 20


def init_worker(threads: int) -> None:
    """Cap the layout model's threads in this worker. pymupdf's layout code
    builds its ONNX sessions without a thread setting, so every session
    would use all cores; the cap is set on the options it passes in."""
    try:
        import onnxruntime as ort
    except ImportError:
        return
    original = ort.InferenceSession.__init__

    def capped(self, *args, **kwargs):
        options = kwargs.get("sess_options")
        if options is None and len(args) > 1:
            options = args[1]
        if options is None:
            options = ort.SessionOptions()
            kwargs["sess_options"] = options
        if not options.intra_op_num_threads:
            options.intra_op_num_threads = threads
            options.inter_op_num_threads = 1
        original(self, *args, **kwargs)

    ort.InferenceSession.__init__ = capped


def page_markdown(doc, number: int) -> Tuple[int, str, bool]:
    """One page as markdown: (page number, text, read with OCR)."""
    import pymupdf4llm

    page = doc[number]
    # OCR only pages without a text layer (scans).
    has_text = len(page.get_text("text").strip()) >= MIN_TEXT_LAYER_CHARS
    md_text = pymupdf4llm.to_markdown(doc, pages=[number], use_ocr=not has_text)
    # Remove pymupdf4llm suggestion line if present
    if md_text.startswith("Consider using the pymupdf_layout"):
        md_text = md_text.split("\n", 1)[-1].lstrip()
    return number, md_text.strip(), not has_text


def read_pages(path: str, numbers: List[int]) -> List[Tuple[int, str, bool]]:
    """Worker task: read some pages of the PDF at path."""
    import pymupdf

    doc = pymupdf.open(path)
    try:
        return [page_markdown(doc, n) for n in numbers]
    finally:
        doc.close()
