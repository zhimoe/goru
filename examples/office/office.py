"""Independent business checks for the generated XLSX and DOCX."""
from pathlib import Path
from zipfile import ZipFile

from docx import Document
from openpyxl import load_workbook


def validate(work: Path) -> bool:
    workbook = load_workbook(work / "summary.xlsx", read_only=True, data_only=False)
    try:
        rows = list(workbook.active.values)
    finally:
        workbook.close()
    with ZipFile(work / "summary.xlsx") as book:
        chart = any(n.startswith("xl/charts/chart") and n.endswith(".xml") for n in book.namelist())
    doc = Document(work / "report.docx")
    body = "\n".join(p.text for p in doc.paragraphs)
    body += "\n".join(c.text for table in doc.tables for row in table.rows for c in row.cells)
    return (rows == [("team", "total"), ("华东", 120), ("华南", 100), ("合计", "=SUM(B2:B3)")]
            and chart and all(v in body for v in ("月结", "华东", "华南", "120", "100", "220", "sales.csv")))
