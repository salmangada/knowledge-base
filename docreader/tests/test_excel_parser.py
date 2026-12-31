"""Excel fallback (openpyxl) keeps every cell value, including 0 and False.

openpyxl is replaced with a stand-in workbook, so no Excel library is needed.
"""
import importlib
import importlib.util
import pathlib
import sys
import types

ROOT = pathlib.Path(__file__).resolve().parent.parent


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


excel = _load_excel_parser()


class FakeSheet:
    def __init__(self, rows):
        self.rows = rows

    def iter_rows(self, values_only=True):
        return iter(self.rows)


class FakeWorkbook:
    def __init__(self, sheets):
        self.sheets = sheets
        self.sheetnames = list(sheets)

    def __getitem__(self, name):
        return FakeSheet(self.sheets[name])

    def close(self):
        pass


def _parse(monkeypatch, sheets):
    fake = types.ModuleType("openpyxl")
    fake.load_workbook = lambda *a, **k: FakeWorkbook(sheets)
    monkeypatch.setitem(sys.modules, "openpyxl", fake)
    return excel.ExcelParser.__new__(excel.ExcelParser)._parse_excel(b"")


def test_zero_and_false_cells_are_kept(monkeypatch):
    out = _parse(monkeypatch, {"Q1": [
        ("item", "qty", "paid"),
        ("bolts", 0, False),
        (0, 0.0, None),
        (None, None, None),
    ]})
    lines = out.splitlines()
    assert "| bolts | 0 | False |" in lines
    assert "| 0 | 0.0 |  |" in lines  # an all-zero row is not dropped
    assert sum(line.startswith("| ") for line in lines) == 4  # header, separator, 2 rows; empty row dropped
