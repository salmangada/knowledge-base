"""Text is cleaned of things that are not text before it is chunked."""
import pathlib
import sys
import time

ROOT = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))

from cleanup import drop_embedded_images, name_table_columns  # noqa: E402

PNG = "data:image/png;base64," + "iVBORw0KGgo+/A" * 200 + "=="


def test_embedded_images_leave_only_their_description():
    assert drop_embedded_images(f"Before ![]({PNG}) after") == "Before  after"
    assert drop_embedded_images(f"![Network diagram]({PNG})") == "[Image: Network diagram]"
    assert drop_embedded_images(f'![Rack]({PNG} "Rack 4")') == "[Image: Rack]"
    assert drop_embedded_images(f'<img alt="Rack" src="{PNG}" width="3">') == "[Image: Rack]"
    # MarkItDown's shortened form.
    assert drop_embedded_images("![Plan](data:image/png;base64...)") == "[Image: Plan]"
    # Descriptions Word writes run over several lines.
    assert drop_embedded_images(f"![A diagram\n\nof racks]({PNG})") == "[Image: A diagram of racks]"


def test_images_defined_at_the_end_of_the_file_are_dropped():
    # How Google Docs exports Markdown.
    text = f"See ![Floor plan][image1] and ![][image2].\n\n[image1]: <{PNG}>\n\n[image2]: <{PNG}>\n"
    out = drop_embedded_images(text)
    assert "base64" not in out and "[Image: Floor plan]" in out and len(out) < 80


def test_ordinary_links_and_images_are_kept():
    text = "![Logo](https://x.test/a.png) [docs](https://x.test) ![r][ref]\n\n[ref]: https://x.test/b.png"
    assert drop_embedded_images(text) == text
    assert drop_embedded_images("Use data:text to start a URI, as in `data:`.") == "Use data:text to start a URI, as in `data:`."


def test_a_large_file_of_images_is_quick():
    big = "\n\n".join(f"Step {i} ![s]({'data:image/png;base64,' + 'A' * 500_000})" for i in range(20))
    started = time.perf_counter()
    out = drop_embedded_images(big)
    assert "AAAA" not in out and out.count("Step") == 20
    assert time.perf_counter() - started < 5


def test_a_table_without_column_names_uses_its_first_row():
    word = "Text\n\n|  |  |\n| --- | --- |\n| Port | VLAN |\n| 1 | A |\n\nEnd"
    assert name_table_columns(word) == "Text\n\n| Port | VLAN |\n| --- | --- |\n| 1 | A |\n\nEnd"
    for same in ("| a | b |\n| --- | --- |\n| 1 | 2 |", "|  |  |\n| --- | --- |", "no table"):
        assert name_table_columns(same) == same
