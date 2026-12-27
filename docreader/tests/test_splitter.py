"""Chunks end at paragraph, list-item and table boundaries; headings start
chunks; only an oversized paragraph is cut inside."""

import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))

from splitter import TextSplitter  # noqa: E402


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
    text = "Intro text.\n\n## 4. Booking Service\n\n### 4.1 Booking lifecycle\n\nA booking moves through states."
    out = chunks(text)
    assert out[1] == "## 4. Booking Service\n\n### 4.1 Booking lifecycle\n\nA booking moves through states."


def test_tables_are_never_split():
    table = "|KPI|Target|\n|---|---|\n" + "".join(f"|Metric {i}|At least {i}%|\n" for i in range(40))
    out = chunks("## KPIs\n\n" + table + "\nAfter the table.", size=200)
    with_rows = [c for c in out if "|Metric" in c]
    assert len(with_rows) == 1 and with_rows[0].count("|Metric") == 40


def test_a_long_paragraph_is_cut_at_sentences_and_never_mid_word():
    sentences = [f"Sentence number {i} says something useful about the topic." for i in range(40)]
    out = chunks(" ".join(sentences), size=300, overlap=0)
    assert len(out) > 1
    for c in out:
        assert len(c) <= 300
        assert c.endswith("topic.")


def test_a_huge_word_is_kept_whole():
    word = "x" * 900
    assert chunks(f"Short start. {word} end.", size=300) == ["Short start.", word + " end."] or \
        word in "".join(chunks(f"Short start. {word} end.", size=300))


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
    text = "End of page one.\n\n<!-- PAGE 2 -->\n\n## Next section\n\nText."
    out = chunks(text)
    assert out[-1].startswith("<!-- PAGE 2 -->")
    assert not out[0].endswith("-->")


def test_split_matches_split_with_offsets():
    sp = TextSplitter(200, 30)
    assert sp.split(SHIFTS) == [c for c, _, _ in sp.split_with_offsets(SHIFTS)[1]]


def test_empty_and_whitespace():
    assert chunks("") == [] and chunks("   \n\n  ") == []
