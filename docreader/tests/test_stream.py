"""ParseDocumentStream: the file goes up in pieces, chunks come back in batches."""
from concurrent import futures

import grpc
import pytest


@pytest.fixture
def stub(server):
    import docreader_pb2_grpc

    srv = grpc.server(futures.ThreadPoolExecutor(max_workers=2))
    docreader_pb2_grpc.add_DocReaderServicer_to_server(server.DocReaderServicer(), srv)
    port = srv.add_insecure_port("127.0.0.1:0")
    srv.start()
    channel = grpc.insecure_channel(f"127.0.0.1:{port}")
    yield docreader_pb2_grpc.DocReaderStub(channel)
    channel.close()
    srv.stop(None)


def requests(text: bytes, file_type="txt", pieces=3, file_size=None, header=True,
             chunk_size=60):
    import docreader_pb2 as pb

    msgs = []
    if header:
        msgs.append(pb.ParseStreamRequest(header=pb.ParseHeader(
            file_name="doc.txt", file_type=file_type, chunk_size=chunk_size,
            chunk_overlap=0,
            file_size=len(text) if file_size is None else file_size,
        )))
    step = max(1, -(-len(text) // pieces))
    for i in range(0, len(text), step):
        msgs.append(pb.ParseStreamRequest(data=text[i:i + step]))
    return iter(msgs)


def collect(responses):
    batches, done = [], None
    for r in responses:
        kind = r.WhichOneof("payload")
        assert done is None, "nothing may follow ParseDone"
        if kind == "batch":
            batches.append(list(r.batch.chunks))
        else:
            done = r.done
    return batches, done


def paragraphs(n):
    return "\n\n".join(f"Paragraph {i} talks about topic {i}." for i in range(n)).encode()


def test_file_in_pieces_returns_all_chunks_then_done(stub):
    text = paragraphs(5)
    batches, done = collect(stub.ParseDocumentStream(requests(text, pieces=4)))

    chunks = [c for b in batches for c in b]
    assert done is not None, "stream must end with ParseDone"
    assert done.total_chunks == len(chunks) > 1
    assert [c.seq for c in chunks] == list(range(len(chunks)))
    # Reassembling the pieces lost nothing: every paragraph is in some chunk.
    joined = "\n".join(c.content for c in chunks)
    for i in range(5):
        assert f"Paragraph {i} " in joined


def test_large_documents_come_back_in_several_batches(stub, server):
    batches, done = collect(stub.ParseDocumentStream(requests(paragraphs(250), pieces=7)))

    assert len(batches) > 1
    assert all(len(b) <= server.BATCH_SIZE for b in batches)
    assert done.total_chunks == sum(len(b) for b in batches)


@pytest.mark.parametrize("kwargs,code", [
    ({"file_type": "exe"}, grpc.StatusCode.INVALID_ARGUMENT),
    ({"file_size": 999}, grpc.StatusCode.DATA_LOSS),
    ({"header": False}, grpc.StatusCode.INVALID_ARGUMENT),
])
def test_bad_requests_fail_with_a_status(stub, kwargs, code):
    with pytest.raises(grpc.RpcError) as err:
        collect(stub.ParseDocumentStream(requests(paragraphs(3), **kwargs)))
    assert err.value.code() == code


def test_file_without_text_is_failed_precondition(stub):
    with pytest.raises(grpc.RpcError) as err:
        collect(stub.ParseDocumentStream(requests(b"   \n\n  ")))
    assert err.value.code() == grpc.StatusCode.FAILED_PRECONDITION


def test_done_reports_how_the_file_was_read(stub):
    """ParseDone carries the stats the document's processing trace shows."""
    text = paragraphs(40)
    _, done = collect(stub.ParseDocumentStream(requests(text, pieces=5)))
    assert done.parser == "text"
    assert done.chars == len(text.decode())
    assert done.processes == 1
    assert done.pages == 0 and done.ocr_pages == 0
    for field in ("receive_ms", "extract_ms", "split_ms"):
        assert getattr(done, field) >= 0
