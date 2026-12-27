import logging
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
from provenance import ProvenanceIndex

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
    provenance = ProvenanceIndex(text)

    chunks = []
    for i, (content, start, end) in enumerate(pieces):
        chunks.append(
            docreader_pb2.DocChunk(
                content=content,
                seq=i,
                start=start,
                end=end,
                metadata=provenance.metadata_for(start, end),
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
