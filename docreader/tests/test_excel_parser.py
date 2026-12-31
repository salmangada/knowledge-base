"""Real workbooks and CSV files. The workbook tests need pandas and openpyxl,
which the DocReader image has."""
import importlib
import importlib.util
import io
import pathlib
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))


def _load_excel_parser():
    name = "real_parsers"
    if name not in sys.modules:
        spec = importlib.util.spec_from_file_location(
            name, ROOT / "parsers" / "__init__.py",
            submodule_search_locations=[str(ROOT / "parsers")])
        package = importlib.util.module_from_spec(spec)
        sys.modules[name] = package
        spec.loader.exec_module(package)
    return importlib.import_module(f"{name}.excel_parser")


parse = _load_excel_parser().ExcelParser().parse


def workbook(**sheets):
    pytest.importorskip("pandas")
    openpyxl = pytest.importorskip("openpyxl")
    wb = openpyxl.Workbook()
    wb.remove(wb.active)
    for name, rows in sheets.items():
        ws = wb.create_sheet(name)
        for row in rows:
            ws.append(row)
    out = io.BytesIO()
    wb.save(out)
    return out.getvalue()


def test_csv_file_in_a_windows_encoding():
    out = parse("Name;City\nJosé;Málaga\n".encode("cp1252"), "People.CSV")
    assert out == "| Name | City |\n| --- | --- |\n| José | Málaga |"


def test_csv_file_with_a_byte_order_mark():
    assert parse("Name,City\nAsha,Oslo\n".encode("utf-8-sig"), "a.csv").startswith("| Name |")


def test_each_sheet_gets_its_name_and_table():
    import datetime
    data = workbook(
        Invoices=[["Q3 report"], [], ["Invoice", "Due", "Amount", "Paid"],
                  ["INV-1", datetime.date(2026, 1, 2), 0, None], ["INV-2", None, 1.5, True]],
        Empty=[],
        Codes=[["Code", "Meaning"], ["NA", "Not applicable"], ["null", "Nothing"]],
    )
    assert parse(data, "book.xlsx") == """## Invoices

Q3 report

| Invoice | Due | Amount | Paid |
| --- | --- | --- | --- |
| INV-1 | 2026-01-02 | 0 |  |
| INV-2 |  | 1.5 | True |

## Codes

| Code | Meaning |
| --- | --- |
| NA | Not applicable |
| null | Nothing |"""


def test_a_file_that_is_not_a_workbook_fails():
    pytest.importorskip("pandas")
    with pytest.raises(Exception):
        parse(b"not a workbook", "book.xlsx")
