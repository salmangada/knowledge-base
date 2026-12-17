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


def _metadata_for(raw_text: str, start: int, end: int) -> str:
    """Derive page, section, and offset provenance for a chunk."""
    page = None
    for match in _PAGE_RE.finditer(raw_text[:start]):
        page = int(match.group(1))

    section = ""
    for match in _HEADING_RE.finditer(raw_text[:start]):
        section = match.group(1).strip()

    metadata = {}
    if page is not None:
        metadata["page"] = page
    if section:
        metadata["section"] = section
    metadata["start"] = start
    metadata["end"] = end
    return json.dumps(metadata, ensure_ascii=False) if metadata else "{}"


class DocReaderServicer(docreader_pb2_grpc.DocReaderServicer):
    def ParseDocument(self, request, context):
        try:
            file_type = request.file_type.lower()
            file_name = request.file_name
            chunk_size = request.chunk_size or 512
            chunk_overlap = request.chunk_overlap or 50

            logger.info(
                f"Parsing document: {file_name} (type={file_type}, "
                f"chunk_size={chunk_size}, overlap={chunk_overlap})"
            )

            parser = PARSERS.get(file_type)
            if parser is None:
                return docreader_pb2.ParseResponse(
                    error=f"Unsupported file type: {file_type}"
                )

            # Extract raw text
            raw_text = parser.parse(request.file_content, file_name)
            if not raw_text or not raw_text.strip():
                return docreader_pb2.ParseResponse(
                    error="No text content extracted from document"
                )

            logger.info(f"Extracted {len(raw_text)} characters from {file_name}")

            # Split into chunks
            splitter = TextSplitter(
                chunk_size=chunk_size, chunk_overlap=chunk_overlap
            )
            text_chunks = splitter.split(raw_text)

            chunks = []
            pos = 0
            for i, text in enumerate(text_chunks):
                start = raw_text.find(text, pos)
                if start == -1:
                    start = pos
                end = start + len(text)
                pos = end

                chunks.append(
                    docreader_pb2.DocChunk(
                        content=text,
                        seq=i,
                        start=start,
                        end=end,
                        metadata=_metadata_for(raw_text, start, end),
                    )
                )

            logger.info(f"Split into {len(chunks)} chunks")
            return docreader_pb2.ParseResponse(chunks=chunks)

        except Exception as e:
            logger.error(f"Parse error: {e}", exc_info=True)
            return docreader_pb2.ParseResponse(error=str(e))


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
