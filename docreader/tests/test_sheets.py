"""Rows of a spreadsheet or CSV file as Markdown."""
import datetime
import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))

from sheets import csv_markdown, rows_markdown  # noqa: E402


def test_rows_become_a_table():
    assert rows_markdown([["item", "qty", "paid"], ["bolts", 0, False], [0, 0.0, None]]) == (
        "| item | qty | paid |\n| --- | --- | --- |\n| bolts | 0 | False |\n| 0 | 0.0 |  |")


def test_empty_rows_and_columns_are_dropped():
    nan = float("nan")
    out = rows_markdown([[None, "A", nan, "B"], [None, None, nan, " "], [None, 1, nan, 2]])
    assert out == "| A | B |\n| --- | --- |\n| 1 | 2 |"
    assert rows_markdown([[None, nan], ["", " "]]) == "" and rows_markdown([]) == ""


def test_title_rows_go_above_the_table():
    out = rows_markdown([["Q3 report", None, None], [None] * 3, ["Prepared by", "Asha", None, None, None],
                         ["Region", "Sales", "Zero", "Tax", "Net"], ["North", 5, 0, 1, 4]])
    assert out == ("Q3 report\n\nPrepared by Asha\n\n"
                   "| Region | Sales | Zero | Tax | Net |\n| --- | --- | --- | --- | --- |\n| North | 5 | 0 | 1 | 4 |")


def test_a_cell_cannot_break_the_table():
    out = rows_markdown([["Name", "Note"], ["Asha", "first line\r\nsecond line"], ["Ravi", "a|b"]])
    assert out.splitlines()[2:] == ["| Asha | first line second line |", "| Ravi | a\\|b |"]


def test_short_and_long_rows_get_every_column():
    out = rows_markdown([["A", "B"], ["1"], ["1", "2", "3"]])
    assert out.splitlines() == ["| A | B |  |", "| --- | --- | --- |", "| 1 |  |  |", "| 1 | 2 | 3 |"]


def test_dates_have_a_time_only_when_there_is_one():
    d = datetime.datetime
    out = rows_markdown([["Due", "Seen"], [d(2026, 1, 2), d(2026, 1, 2, 14, 30)], [datetime.date(2026, 3, 4), "x"]])
    assert "| 2026-01-02 | 2026-01-02 14:30:00 |" in out and "| 2026-03-04 | x |" in out


def test_csv_separators():
    want = "| Name | City | Amount |\n| --- | --- | --- |\n| Asha | Oslo | 1,5 |\n| Ravi | Lima | 2,5 |"
    for sep in ";\t|":
        assert csv_markdown(f"Name{sep}City{sep}Amount\nAsha{sep}Oslo{sep}1,5\nRavi{sep}Lima{sep}2,5\n") == want
    assert csv_markdown('Name,City,Amount\nAsha,Oslo,"1,5"\nRavi,Lima,"2,5"\n') == want
    # Commas and semicolons in the text do not decide it.
    assert csv_markdown('Name,Note\nAsha,"a; b; c"\nRavi,"d; e"\n').splitlines()[0] == "| Name | Note |"


def test_csv_with_one_column_or_nothing():
    assert csv_markdown("Name\nAsha\n") == "| Name |\n| --- |\n| Asha |"
    assert csv_markdown("") == ""


def test_csv_cells_may_be_long_and_hold_line_breaks():
    out = csv_markdown('Name,Note\nAsha,"' + "x" * 200_000 + '\nend"\n')
    assert out.count("\n") == 2 and out.endswith("x end |")
