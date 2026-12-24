import bisect
import logging
import json
import re
import sys
from concurrent import futures

import grpc
from grpc_health.v1 import health, health_pb2, health_pb2_grpc

import docreader_pb2
import docreader_pb2_grpc
from parsers.pdf_parser import PDFParser
from parsers.docx_parser import DocxParser
from parsers.excel_parser import ExcelParser
from parsers.image_parser import ImageParser
from parsers.text_parser import TextParser
from splitter import TextSplitter

logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s [%(levelname)s] %(message)s",
)
logger = logging.getLogger(__name__)

PARSERS = {
    "pdf": PDFParser(),
    "docx": DocxParser(),
    "xlsx": ExcelParser(),
    "csv": ExcelParser(),
    "image": ImageParser(),
    "txt": TextParser(),
    "markdown": TextParser(),
}

_PAGE_RE = re.compile(r"<!-- PAGE (\d+) -->")
_HEADING_RE = re.compile(r"^#{1,6}\s+(.+?)\s*$", re.MULTILINE)


class _Provenance:
    """Page and section lookup for chunks of one text.

    Finds every page marker and heading once, then answers each chunk with a
    binary search, so the whole document costs O(n + chunks * log n). (The
    old way rescanned the text before every chunk: quadratic, minutes for a
    few MB of text.) A chunk gets the last marker and heading that start at
    or before its own start.
    """

    def __init__(self, text: str):
        pages = [(m.start(), int(m.group(1))) for m in _PAGE_RE.finditer(text)]
        heads = [(m.start(), m.group(1).strip()) for m in _HEADING_RE.finditer(text)]
        self._page_at = [p for p, _ in pages]
        self._pages = [n for _, n in pages]
        self._head_at = [p for p, _ in heads]
        self._heads = [h for _, h in heads]

    def metadata(self, start: int, end: int) -> str:
        metadata = {}
        i = bisect.bisect_right(self._page_at, start)
        if i:
            metadata["page"] = self._pages[i - 1]
        i = bisect.bisect_right(self._head_at, start)
        if i and self._heads[i - 1]:
            metadata["section"] = self._heads[i - 1]
        metadata["start"] = start
        metadata["end"] = end
        return json.dumps(metadata, ensure_ascii=False)


BATCH_SIZE = 100


class ParseFailure(Exception):
    """A parse that cannot succeed as requested; code is the gRPC status."""

    def __init__(self, code: grpc.StatusCode, message: str):
        super().__init__(message)
        self.code = code
        self.message = message


def parse_to_chunks(content: bytes, file_name: str, file_type: str,
                    chunk_size: int, chunk_overlap: int):
    """Parse a file and split it into DocChunk messages, in document order."""
    file_type = file_type.lower()
    chunk_size = chunk_size or 512
    chunk_overlap = chunk_overlap or 50

    logger.info(
        f"Parsing document: {file_name} (type={file_type}, "
        f"chunk_size={chunk_size}, overlap={chunk_overlap})"
    )

    parser = PARSERS.get(file_type)
    if parser is None:
        raise ParseFailure(grpc.StatusCode.INVALID_ARGUMENT,
                           f"Unsupported file type: {file_type}")

    raw_text = parser.parse(content, file_name)
    if not raw_text or not raw_text.strip():
        raise ParseFailure(grpc.StatusCode.FAILED_PRECONDITION,
                           "No text content extracted from document")

    logger.info(f"Extracted {len(raw_text)} characters from {file_name}")

    splitter = TextSplitter(chunk_size=chunk_size, chunk_overlap=chunk_overlap)
    # Offsets, pages and sections all refer to the splitter's normalized text,
    # which is what the chunks were cut from.
    text, pieces = splitter.split_with_offsets(raw_text)
    provenance = _Provenance(text)

    chunks = []
    for i, (content, start, end) in enumerate(pieces):
        chunks.append(
            docreader_pb2.DocChunk(
                content=content,
                seq=i,
                start=start,
                end=end,
                metadata=provenance.metadata(start, end),
            )
        )

    logger.info(f"Split into {len(chunks)} chunks")
    return chunks


def _read_upload(request_iterator):
    """Collect the header and file bytes of a ParseDocumentStream call."""
    header = None
    data = bytearray()
    for msg in request_iterator:
        kind = msg.WhichOneof("payload")
        if kind == "header":
            if header is not None:
                raise ParseFailure(grpc.StatusCode.INVALID_ARGUMENT,
                                   "header sent twice")
            header = msg.header
        elif kind == "data":
            if header is None:
                raise ParseFailure(grpc.StatusCode.INVALID_ARGUMENT,
                                   "file data sent before the header")
            data.extend(msg.data)
    if header is None:
        raise ParseFailure(grpc.StatusCode.INVALID_ARGUMENT, "missing header")
    if header.file_size and len(data) != header.file_size:
        raise ParseFailure(
            grpc.StatusCode.DATA_LOSS,
            f"received {len(data)} of {header.file_size} bytes",
        )
    return header, bytes(data)


class DocReaderServicer(docreader_pb2_grpc.DocReaderServicer):
    def ParseDocumentStream(self, request_iterator, context):
        try:
            header, content = _read_upload(request_iterator)
            chunks = parse_to_chunks(
                content, header.file_name, header.file_type,
                header.chunk_size, header.chunk_overlap,
            )
        except ParseFailure as e:
            logger.warning(f"Parse rejected: {e.message}")
            context.abort(e.code, e.message)
        except Exception as e:
            logger.error(f"Parse error: {e}", exc_info=True)
            context.abort(grpc.StatusCode.INTERNAL, str(e))

        for i in range(0, len(chunks), BATCH_SIZE):
            yield docreader_pb2.ParseStreamResponse(
                batch=docreader_pb2.ChunkBatch(chunks=chunks[i:i + BATCH_SIZE])
            )
        yield docreader_pb2.ParseStreamResponse(
            done=docreader_pb2.ParseDone(total_chunks=len(chunks))
        )


def serve():
    server = grpc.server(
        futures.ThreadPoolExecutor(max_workers=10),
        options=[
            ("grpc.max_send_message_length", 100 * 1024 * 1024),
            ("grpc.max_receive_message_length", 100 * 1024 * 1024),
        ],
    )

    docreader_pb2_grpc.add_DocReaderServicer_to_server(DocReaderServicer(), server)

    # Health check service
    health_servicer = health.HealthServicer()
    health_pb2_grpc.add_HealthServicer_to_server(health_servicer, server)
    health_servicer.set(
        "docreader.DocReader", health_pb2.HealthCheckResponse.SERVING
    )
    health_servicer.set("", health_pb2.HealthCheckResponse.SERVING)

    server.add_insecure_port("[::]:50051")
    logger.info("DocReader gRPC server starting on port 50051")
    server.start()
    server.wait_for_termination()


if __name__ == "__main__":
    serve()
