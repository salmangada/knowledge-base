"""Chunks end at paragraph, list-item and table-row boundaries; headings start
chunks, except that short sections are joined; only an oversized paragraph is
cut inside."""

import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))

from splitter import MAX_CHUNK_CHARS, SHORT_CHARS, TextSplitter  # noqa: E402


def chunks(text, size=512, overlap=50):
    normalized, out = TextSplitter(size, overlap).split_with_offsets(text)
    for chunk, start, end in out:
        assert normalized[start:end] == chunk
        assert chunk == chunk.strip()
    return [c for c, _, _ in out]


SHIFTS = """## 2. Site layout

The site has 14 dock doors. Doors 1 to 4 are reserved for reefer trucks and have dock shelters with air curtains. Doors 5 to 10 serve the receiving hall, and doors 11 to 14 serve the dispatch hall.

Chamber B contains a separate, locked pharma cage of 600 pallet positions. Only staff with a valid Good Distribution Practice certificate may enter the pharma cage.

## 3. Shift Pattern and Staffing

The site runs 24 hours a day, 7 days a week, in three shifts:

- Shift 1: 06:00 to 14:00

- Shift 2: 14:00 to 22:00

- Shift 3: 22:00 to 06:00

Each shift has one shift lead, one inventory controller and one quality checker on duty at all times.
"""


def test_a_heading_starts_a_chunk_and_list_items_stay_whole():
    out = chunks(SHIFTS)
    shift = [c for c in out if "Shift 2" in c]
    assert len(shift) == 1
    assert shift[0].startswith("## 3. Shift Pattern")
    assert "- Shift 1: 06:00 to 14:00" in shift[0] and "- Shift 3: 22:00 to 06:00" in shift[0]
    # The previous section does not run into the new one.
    assert not any("pharma cage" in c and "Shift" in c for c in out)


def test_chunks_end_at_block_boundaries():
    text = "\n\n".join(f"Paragraph {i}. " + "Some words here. " * 6 for i in range(30))
    for c in chunks(text, size=300, overlap=0):
        assert c.endswith("here."), c[-40:]


def test_consecutive_headings_stay_with_their_content():
    text = "Intro text. " * 15 + "\n\n## 4. Booking Service\n\n### 4.1 Booking lifecycle\n\n" + "A booking moves through states. " * 6
    out = chunks(text)
    assert out[1].startswith("## 4. Booking Service\n\n### 4.1 Booking lifecycle\n\nA booking moves")


def rows(n, name="Metric"):
    return "".join(f"|{name} {i}|At least {i}%|\n" for i in range(n))


def test_a_table_that_fits_stays_whole():
    out = chunks("## KPIs\n\n|KPI|Target|\n|---|---|\n" + rows(10) + "\nAfter the table.", size=400)
    assert len(out) == 1 and out[0].count("|Metric") == 10


def test_a_long_table_is_cut_between_rows():
    table = "|KPI|Target|\n|---|---|\n" + rows(200)
    out = chunks("## KPIs\n\n" + table + "\nAfter the table.", size=300, overlap=0)
    assert len(out) > 10 and all(len(c) <= 300 for c in out)
    lines = [line for c in out for line in c.splitlines() if line.startswith("|Metric")]
    assert lines == rows(200).splitlines()  # every row once, whole and in order
    # The column names are never left alone in a chunk.
    assert out[0].startswith("## KPIs\n\n|KPI|Target|\n|---|---|\n|Metric 0|")


def test_a_row_longer_than_a_chunk_stays_whole():
    table = "|A|B|\n|---|---|\n|x|" + "word " * 100 + "|\n|y|short|\n"
    out = chunks(table, size=100, overlap=0)
    assert any(c.count("word") == 100 and c.endswith("|") for c in out)
    assert any("|y|short|" in c for c in out)


def test_code_stays_whole_unless_it_is_very_long():
    def code(n):
        return "```go\n" + "\n".join(f"func step{i}() {{ run({i}) }}" for i in range(n)) + "\n```"
    assert chunks("Intro.\n\n" + code(40), size=300)[-1] == code(40)
    out = chunks(code(400), size=300, overlap=0)
    assert len(out) > 1 and all(len(c) <= MAX_CHUNK_CHARS for c in out)
    assert "\n".join(out) == code(400)  # cut at line ends


def test_nothing_is_longer_than_the_limit():
    text = "Short start. " + "x" * 10_000 + "\n\n|a|b|\n|---|---|\n|" + "y" * 5_000 + "|z|\n\n$$" + "w" * 5_000 + "$$"
    out = chunks(text, size=300, overlap=0)
    assert max(map(len, out)) <= MAX_CHUNK_CHARS
    assert "".join(out).count("x") == 10_000 and "".join(out).count("y") == 5_000


SERVICE = """## tariff-sync (SVC-1)

**Owning team:** Team Rail | **Language:** Kotlin

### Overview

{overview}

### Dependencies

tariff-sync depends on lane-gateway for audit logging. It has no other dependencies today.

### Configuration

|Key|Value|
|---|---|
|batch_size|500|

### Changelog

Version 2 raised the timeout.

## order-ingestor (SVC-2)

**Owning team:** Team Coot | **Language:** Rust
"""


def test_a_short_section_joins_its_neighbour_under_the_same_parent():
    out = chunks(SERVICE.format(overview="It keeps tariff tables in sync. " * 15), size=512)
    # The few words under the parent heading go with its first sub-section.
    assert out[0].startswith("## tariff-sync") and "### Overview" in out[0]
    # Short sub-sections share a chunk.
    assert out[1].startswith("### Dependencies") and "### Configuration" in out[1] and "### Changelog" in out[1]
    # The next service starts its own chunk.
    assert out[2].startswith("## order-ingestor") and len(out) == 3


def test_long_sections_are_not_joined():
    body = "This section has quite a lot to say about its own topic. " * 4
    out = chunks(f"## A\n\n{body}\n\n## B\n\n{body}", size=512)
    assert len(out) == 2 and out[1].startswith("## B")


def test_the_short_end_of_a_section_joins_the_text_before_it():
    para = "A sentence of a long paragraph that fills the chunk. " * 10
    out = chunks(f"## A\n\n{para}\n\nThe last word.\n\n## B\n\n{para}", size=512, overlap=0)
    assert len(out) == 2 and out[0].endswith("The last word.") and out[1].startswith("## B")


def test_the_first_words_of_a_section_stay_with_the_rest_of_it():
    before = "## 2.1 Flow\n\n" + "The booking is written first. " * 14
    topics = "|Topic|Use|\n|---|---|\n" + rows(20)[:-1]
    out = chunks(f"{before}\n\n## 2.2 Event bus\n\nThe main topics are:\n\n{topics}")
    assert len(out) == 2 and out[1].startswith("## 2.2 Event bus") and out[1].endswith(topics)
    # Also when the rest is a sub-section.
    out = chunks(f"{before}\n\n## 3 Quotes\n\nIn short:\n\n### 3.1 Prices\n\n" + "A price is valid for a day. " * 10)
    assert len(out) == 2 and out[1].startswith("## 3 Quotes") and "### 3.1 Prices" in out[1]


def test_a_short_paragraph_of_a_long_section_stays_a_chunk():
    para = "A sentence of a long paragraph that fills the chunk. " * 9
    rule = "No one may work alone in the frozen chamber, and the minimum staffing is two people at any time."
    assert chunks(f"## A\n\n{para}\n\n{rule}", overlap=0)[-1] == rule


def test_small_chunk_sizes_are_kept():
    out = chunks("\n\n".join(f"## Part {i}\n\nThis is a sentence about part number {i}." for i in range(9)), size=60)
    assert len(out) == 9  # short for a chunk of 512, not for one of 60


def test_joined_chunks_have_a_size_limit():
    text = "# Terms\n\n" + "\n\n".join(f"## Term {i}\n\nMeans the number {i}." for i in range(200))
    out = chunks(text, size=512)
    assert len(out) < 20
    assert all(200 < len(c) <= 512 + SHORT_CHARS for c in out[:-1])


def test_a_long_paragraph_is_cut_at_sentences_and_never_mid_word():
    sentences = [f"Sentence number {i} says something useful about the topic." for i in range(40)]
    out = chunks(" ".join(sentences), size=300, overlap=0)
    assert len(out) > 1
    for c in out:
        assert len(c) <= 300
        assert c.endswith("topic.")


def test_a_huge_word_is_kept_whole():
    word = "x" * 900
    assert any(word in c for c in chunks(f"Short start. {word} end.", size=300))


def test_overlap_repeats_only_whole_pieces_within_a_section():
    text = "\n\n".join(["First paragraph of the section, long enough to matter here."] * 3 +
                       ["Short tail."] + ["Another paragraph that does not fit in the first chunk at all."] * 3)
    out = chunks(text, size=200, overlap=20)
    joined = [c for c in out if c.startswith("Short tail.")]
    assert joined, out  # the short last piece is repeated at the start of the next chunk
    assert not any(c.startswith("## ") is False and re.match(r"^\w+ \w+$", c) for c in out)


def test_no_overlap_across_a_heading():
    text = "Body of A. Short.\n\n## B\n\nBody of B."
    out = chunks(text, size=20, overlap=15)
    assert out[-1] == "## B\n\nBody of B."


def test_page_markers_lead_the_content_after_them():
    text = "Text of page one. " * 10 + "\n\n<!-- PAGE 2 -->\n\n## Next section\n\n" + "Text of page two. " * 10
    out = chunks(text)
    assert out[-1].startswith("<!-- PAGE 2 -->")
    assert not out[0].endswith("-->")


def test_split_matches_split_with_offsets():
    sp = TextSplitter(200, 30)
    assert sp.split(SHIFTS) == [c for c, _, _ in sp.split_with_offsets(SHIFTS)[1]]


def test_empty_and_whitespace():
    assert chunks("") == [] and chunks("   \n\n  ") == []
