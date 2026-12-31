"""Chunk offsets, page and section metadata, and their cost on large text."""
import json
import pathlib
import re
import sys
import time

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent.parent))

from splitter import SPLITTER_VERSION  # noqa: E402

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


def expected(text, start, end):
    """The last page marker and heading before the chunk's first body line."""
    at = start
    for line in text[start:end].splitlines(keepends=True):
        if line.strip() and not PAGE.match(line) and not HEADING.match(line):
            break
        at += len(line)
    page = section = None
    for m in PAGE.finditer(text):
        if m.start() <= at:
            page = int(m.group(1))
    for m in HEADING.finditer(text):
        if m.start() <= at:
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
        assert meta["splitter"] == SPLITTER_VERSION
    # Overlapping chunks used to drift further and further past the text.
    assert chunks[-1].end == len(normalized)


def test_page_and_section_of_each_chunk(server):
    text = book()
    normalized = re.sub(r"\n{3,}", "\n\n", text.strip())
    for c in parse(server, text):
        meta = json.loads(c.metadata)
        page, section = expected(normalized, c.start, c.end)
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


def places(text):
    """The metadata a one-line chunk gets for each body line of text."""
    from provenance import ProvenanceIndex
    prov = ProvenanceIndex(text)
    out, at = {}, 0
    for line in text.splitlines(keepends=True):
        if line.strip():
            out[line.strip()] = json.loads(prov.metadata_for(at, at + len(line)))
        at += len(line)
    return out


def test_section_path_follows_the_heading_levels(server):
    got = places("""before
# Guide
a
## Enterprise plan
b
### Limits
c
#### Burst
d
## Free plan
e
# Appendix
f
### Skipped a level
g
""")
    paths = {k: v.get("section_path") for k, v in got.items() if len(k) == 1}
    assert paths == {
        "a": None,  # nothing above it
        "b": "Guide > Enterprise plan",
        "c": "Guide > Enterprise plan > Limits",
        "d": "Enterprise plan > Limits > Burst",  # the closest three
        "e": "Guide > Free plan",
        "f": None,
        "g": "Appendix > Skipped a level",
    }
    assert got["c"]["section"] == "Limits"
    assert "section" not in got["before"] and "section_path" not in got["before"]


def test_chunk_that_opens_with_headings_belongs_to_them(server):
    from provenance import ProvenanceIndex
    text = "# Old\nold text\n<!-- PAGE 3 -->\n\n# Picking\n\n## Waves\n\nOrders are released."
    prov = ProvenanceIndex(text)
    at = text.index("<!-- PAGE")
    meta = json.loads(prov.metadata_for(at, len(text)))
    assert (meta["page"], meta["section"], meta["section_path"]) == (3, "Waves", "Picking > Waves")

    # Headings at the end of a page, with their text on the next one.
    text = "<!-- PAGE 1 -->\n# Receiving\n<!-- PAGE 2 -->\n## Slots\nTrucks book a slot."
    meta = json.loads(ProvenanceIndex(text).metadata_for(text.index("# Rec"), len(text)))
    assert (meta["page"], meta["section_path"]) == (2, "Receiving > Slots")
    assert meta["start"] == text.index("# Rec")


def test_headings_are_stored_without_markup(server):
    got = places("# **_5. Storage_**\n## `retention.ms` and [Quotas](http://x.test)\na\n# snake_case * 2\nb\n")
    assert got["a"]["section"] == "retention.ms and Quotas"
    assert got["a"]["section_path"] == "5. Storage > retention.ms and Quotas"
    assert got["b"]["section"] == "snake_case * 2"


def test_comments_in_code_are_not_headings(server):
    got = places("# Setup\n## Install\n```bash\n# get the package\nrun\n```\na\n~~~\n# x\n```\n~~~\nb\n")
    assert got["run"]["section"] == "Install"
    assert got["a"]["section_path"] == got["b"]["section_path"] == "Setup > Install"
    # A fence that never closes hides nothing.
    assert places("```\ncode\n# Real\na\n")["a"]["section"] == "Real"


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


def test_a_very_long_heading_is_cut(server):
    got = places("# " + "_a " * 400_000 + "\nbody\n")
    assert len(got["body"]["section"]) <= 200


def test_a_chunk_with_several_sections_belongs_to_their_parent(server):
    text = "# Book\n\n## tariff-sync\n\nOwned by Rail.\n\n### Config\n\nbatch 5\n\n### Limits\n\nnone\n\n### Empty"
    from provenance import ProvenanceIndex
    prov = ProvenanceIndex(text)

    def path(start, end=len(text)):
        meta = json.loads(prov.metadata_for(start, end))
        return meta.get("section_path", meta["section"])

    config, limits, empty = (text.index(f"### {h}") for h in ("Config", "Limits", "Empty"))
    assert path(config, limits) == "Book > tariff-sync > Config"
    assert path(config, empty) == "Book > tariff-sync"
    assert path(text.index("## tariff"), limits) == "Book > tariff-sync"
    # A heading with no text of its own in the chunk does not count.
    assert path(limits) == "Book > tariff-sync > Limits"
    # Sections without a common parent: the first one names the chunk.
    two = "## A\n\na\n\n## B\n\nb"
    assert json.loads(ProvenanceIndex(two).metadata_for(0, len(two)))["section"] == "A"
    # Text before the first heading takes the section it was joined with.
    intro = "Draft\n\n## A\n\na"
    assert json.loads(ProvenanceIndex(intro).metadata_for(0, len(intro)))["section"] == "A"
