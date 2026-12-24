"""Chunk offsets, page and section metadata, and their cost on large text."""
import json
import re
import time

PAGE = re.compile(r"<!-- PAGE (\d+) -->")
HEADING = re.compile(r"^#{1,6}\s+(.+?)\s*$", re.MULTILINE)


def book(pages=30, paragraphs=20):
    out = []
    for p in range(1, pages + 1):
        out.append(f"<!-- PAGE {p} -->\n\n# Chapter {p}\n\n")
        for k in range(paragraphs):
            out.append(f"Page {p} paragraph {k} has a few sentences. " * 3)
            # Extra blank lines are collapsed by the splitter.
            out.append("\n\n\n\n" if k % 5 == 0 else "\n\n")
    return "".join(out)


def parse(server, text, size=512, overlap=50):
    return server.parse_to_chunks(text.encode(), "book.md", "markdown", size, overlap)


def expected(text, start):
    """The last page marker and heading starting at or before start."""
    page = section = None
    for m in PAGE.finditer(text):
        if m.start() <= start:
            page = int(m.group(1))
    for m in HEADING.finditer(text):
        if m.start() <= start:
            section = m.group(1).strip()
    return page, section


def test_offsets_point_at_the_chunk(server):
    text = book()
    normalized = re.sub(r"\n{3,}", "\n\n", text.strip())
    chunks = parse(server, text)
    assert len(chunks) > 50
    for c in chunks:
        assert normalized[c.start:c.end] == c.content
        meta = json.loads(c.metadata)
        assert (meta["start"], meta["end"]) == (c.start, c.end)
    # Overlapping chunks used to drift further and further past the text.
    assert chunks[-1].end == len(normalized)


def test_page_and_section_of_each_chunk(server):
    text = book()
    normalized = re.sub(r"\n{3,}", "\n\n", text.strip())
    for c in parse(server, text):
        meta = json.loads(c.metadata)
        page, section = expected(normalized, c.start)
        assert meta.get("page") == page
        assert meta.get("section") == section
        # Every paragraph names its page, so the label is checkable.
        first = re.search(r"Page (\d+) paragraph", c.content)
        if first and c.content.startswith("Page"):
            assert meta["page"] == int(first.group(1))


def test_marker_or_heading_at_the_chunk_start_counts(server):
    text = "intro\n\n<!-- PAGE 2 -->\n\n# Alpha\ntext a\n\n# Beta\ntext b"
    from provenance import ProvenanceIndex
    prov = ProvenanceIndex(text)

    def meta(at):
        return json.loads(prov.metadata_for(at, at + 1))

    beta, page2 = text.index("# Beta"), text.index("<!-- PAGE 2")
    assert meta(beta)["section"] == "Beta"           # starts with its heading
    assert meta(beta - 1)["section"] == "Alpha"      # just before it
    assert meta(page2)["page"] == 2                  # starts with the marker
    assert "page" not in meta(page2 - 1) and "section" not in meta(0)


def test_no_markers_no_page_or_section(server):
    chunks = parse(server, "plain words. " * 500, size=100, overlap=20)
    for c in chunks:
        meta = json.loads(c.metadata)
        assert "page" not in meta and "section" not in meta


def test_large_text_is_linear(server):
    text = book(pages=650, paragraphs=60)  # over 5 MB
    assert len(text) > 5_000_000
    started = time.perf_counter()
    chunks = parse(server, text)
    took = time.perf_counter() - started
    assert len(chunks) > 10_000
    # The old per-chunk rescan took minutes here.
    assert took < 30, f"{len(text)} chars took {took:.1f}s"
