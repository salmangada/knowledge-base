"""Every part of a long table says what its columns are."""
import json
import time


def parse(server, text, size=300, overlap=0):
    return server.parse_to_chunks(text.encode(), "book.md", "markdown", size, overlap)


HEADER = "| ID | Name | Leave days |\n| --- | --- | --- |"


def table(n):
    return HEADER + "\n" + "\n".join(f"| EMP-{i} | Asha {i} | {i % 30} |" for i in range(n))


def test_every_part_of_a_long_table_repeats_its_header(server):
    text = "# People\n\n" + table(100) + "\n\nThat was the table."
    chunks = parse(server, text)
    assert len(chunks) > 5
    assert chunks[0].content.startswith("# People\n\n" + HEADER)
    assert "header_chars" not in json.loads(chunks[0].metadata)
    for c in chunks[1:]:
        meta = json.loads(c.metadata)
        assert c.content.startswith(HEADER + "\n| EMP-")
        assert meta["header_chars"] == len(HEADER) + 1
        # Without the repeated header a chunk is still a slice of the document.
        assert text[meta["start"]:meta["end"]] == c.content[meta["header_chars"]:]


def test_the_text_after_a_table_gets_no_header(server):
    text = table(100) + "\n\n" + "A closing sentence about the people listed above. " * 12
    last = parse(server, text)[-1]
    assert "header_chars" not in json.loads(last.metadata) and "| ID |" not in last.content


def test_a_very_long_header_is_not_repeated(server):
    wide = "| " + " | ".join(f"Column number {i}" for i in range(400)) + " |\n|" + " --- |" * 400
    row = "| " + " | ".join(str(i) for i in range(400)) + " |"
    chunks = parse(server, wide + ("\n" + row) * 3)
    from splitter import MAX_CHUNK_CHARS
    assert max(len(c.content) for c in chunks) <= MAX_CHUNK_CHARS
    assert not any("header_chars" in json.loads(c.metadata) for c in chunks)


def test_a_huge_table_is_quick(server):
    started = time.perf_counter()
    chunks = parse(server, table(60_000), size=512)
    assert len(chunks) > 3_000 and chunks[-1].content.startswith(HEADER)
    assert time.perf_counter() - started < 10
