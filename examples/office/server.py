"""Optional, local monthly settlement tool. Start with an explicit trusted workspace."""
import csv
import hashlib
import io
import json
import re
import shutil
import sys
import tempfile
from decimal import Decimal
from pathlib import Path

from docx import Document
from mcp.server.fastmcp import FastMCP
from mcp.types import ToolAnnotations
from openpyxl import Workbook
from openpyxl.chart import BarChart, Reference

LIMIT = 8 << 20


def aggregate(data: bytes) -> dict[str, Decimal]:
    reader = csv.DictReader(io.StringIO(data.decode("utf-8-sig"), newline=""), strict=True)
    fields = reader.fieldnames or []
    if len(fields) != len(set(fields)) or not {"team", "amount", "status"} <= set(fields):
        raise ValueError("expected unique columns including team, amount, status")
    totals: dict[str, Decimal] = {}
    for row in reader:
        team = (row["team"] or "").strip()
        amount = row["amount"] or ""
        if None in row or None in row.values() or row["status"] not in {"paid", "pending"}:
            raise ValueError(f"invalid row or status at line {reader.line_num}")
        if not team or len(team) > 80 or not team.isprintable() or team[0] in "=+-@":
            raise ValueError(f"invalid team at line {reader.line_num}")
        if not re.fullmatch(r"-?[0-9]{1,10}(?:\.[0-9]{1,2})?", amount):
            raise ValueError(f"invalid amount at line {reader.line_num}")
        if row["status"] == "paid":
            totals[team] = totals.get(team, Decimal(0)) + Decimal(amount)
        if len(totals) > 100 or sum(map(abs, totals.values())) >= 10**12:
            raise ValueError("report exceeds team or amount limit")
    if not totals:
        raise ValueError("no paid transactions")
    return dict(sorted(totals.items()))


def render(root: Path, source: str) -> str:
    path = Path(source)
    if (path.is_absolute() or path.suffix.lower() != ".csv" or path.name.startswith(".")
            or (path.parent != Path(".") and not re.fullmatch(r"goru-upload-[0-9a-f-]{36}", path.parent.as_posix()))):
        raise ValueError("expected a workspace CSV or uploaded CSV")
    src = root / path
    if src.parent.is_symlink() or src.is_symlink() or not src.is_file() or not src.resolve().is_relative_to(root):
        raise ValueError("expected a regular workspace file")
    with src.open("rb") as f:
        data = f.read(LIMIT + 1)
    if len(data) > LIMIT:
        raise ValueError("CSV exceeds 8 MiB")
    totals = aggregate(data)
    book = Workbook()
    sheet = book.active
    sheet.title = "月结"
    sheet.append(["team", "total"])
    doc = Document()
    doc.add_heading("月结", 0)
    doc.add_paragraph(f"来源 {path.as_posix()}\nSHA-256 {hashlib.sha256(data).hexdigest()}")
    doc.add_paragraph("仅计入 paid，退款以负数计入。")
    table = doc.add_table(rows=0, cols=2)
    table.style = "Table Grid"
    for name, value in totals.items():
        sheet.append([name, value])
        left, right = table.add_row().cells
        left.text, right.text = name, f"{value:.2f}"
    doc.add_paragraph(f"合计 {sum(totals.values()):.2f}")
    end = len(totals) + 1
    sheet.append(["合计", f"=SUM(B2:B{end})"])
    for cell in sheet["B"][1:]:
        cell.number_format = "0.00"
    chart = BarChart()
    chart.title = "团队已支付净额"
    chart.add_data(Reference(sheet, min_col=2, min_row=2, max_row=end))
    chart.set_categories(Reference(sheet, min_col=1, min_row=2, max_row=end))
    sheet.add_chart(chart, "D2")
    out = Path(tempfile.mkdtemp(dir=root, prefix="settlement-"))
    try:
        book.save(out / "summary.xlsx")
        doc.save(out / "report.docx")
    except Exception:
        shutil.rmtree(out)
        raise
    finally:
        book.close()
    return json.dumps([f"{out.name}/summary.xlsx", f"{out.name}/report.docx"])


def main(root: Path) -> None:
    server = FastMCP("office")

    @server.tool(annotations=ToolAnnotations(readOnlyHint=False, destructiveHint=False, openWorldHint=False))
    def settlement(source: str) -> str:
        """Generate an XLSX chart and DOCX report for a UTF-8 workspace CSV (team,amount,status). Sum paid including refunds, exclude pending. Returns two paths for publish_artifact."""
        return render(root, source)

    server.run(transport="stdio")


if __name__ == "__main__":
    main(Path(sys.argv[1]).resolve(strict=True))
