import importlib.util
import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
spec = importlib.util.spec_from_file_location("pdf_cleanup", ROOT / "parsers" / "pdf_cleanup.py")
cleanup = importlib.util.module_from_spec(spec)
spec.loader.exec_module(cleanup)
clean = cleanup.clean_pdf_text

HEADER = "Orion Cold Storage | Site PNQ-2 Operations Manual | Rev 4 | Internal"


WORDS = ["Alpha", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot", "Golf"]


def page(n, body, header=True, footer=True):
    parts = [f"<!-- PAGE {n} -->", ""]
    if header and n > 1:
        parts += [HEADER, ""]
    parts.append(body)
    if footer:
        parts += ["", f"Page {n}"]
    return "\n".join(parts)


def test_running_header_and_page_numbers_are_removed():
    text = "\n\n".join(page(n, f"{WORDS[n]} section text.") for n in range(1, 6))
    out = clean(text)
    assert HEADER not in out
    assert "Page 3" not in out
    for n in range(1, 6):
        assert f"<!-- PAGE {n} -->" in out and f"{WORDS[n]} section text." in out


def test_numbered_body_lines_are_not_furniture():
    text = "\n\n".join(page(n, f"Step {n}: check the seals.", header=False, footer=False) for n in range(1, 6))
    for n in range(1, 6):
        assert f"Step {n}: check the seals." in clean(text)


def test_table_continued_on_the_next_page_is_joined():
    p4 = "## KPIs\n\n|KPI|Target|\n|---|---|\n|Dock-to-stock time|Below 4 hours|\n|Pick accuracy|At least 99.8%|"
    p5 = "|KPI|Target|\n|---|---|\n|Damage rate|Below 0.1%|\n\nIf a target is missed twice, act."
    text = "\n\n".join([page(3, "Earlier."), page(4, p4), page(5, p5), page(6, "Later.")])
    out = clean(text)
    assert out.count("|KPI|Target|") == 1
    table = out[out.index("|KPI|Target|"): out.index("<!-- PAGE 5 -->")]
    assert "|Dock-to-stock time|" in table and "|Damage rate|Below 0.1%|" in table
    assert "If a target is missed twice" in out[out.index("<!-- PAGE 5 -->"):]


def test_different_tables_are_not_joined():
    p1 = "|A|B|\n|---|---|\n|1|2|"
    p2 = "|C|D|\n|---|---|\n|3|4|"
    text = "\n\n".join([page(1, p1), page(2, p2), page(3, "x"), page(4, "y")])
    out = clean(text)
    assert "|A|B|" in out and "|C|D|" in out


def test_repeated_body_lines_in_the_middle_of_pages_stay():
    def body(n):
        return f"{WORDS[n]} one.\n{WORDS[n]} two.\n\nAlways wear gloves.\n\n{WORDS[n]} three.\n{WORDS[n]} four."
    text = "\n\n".join(page(n, body(n), header=False, footer=False) for n in range(1, 6))
    assert clean(text).count("Always wear gloves.") == 5


def test_text_without_markers_is_unchanged():
    text = "Page 1\n\nSome text\n\nPage 2"
    assert clean(text) == text
