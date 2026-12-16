"""Optional, local document and monthly settlement tools. Start with an explicit trusted workspace."""
import csv
import hashlib
import io
import json
import math
import re
import shutil
import sys
import tempfile
import warnings
from decimal import Decimal
from pathlib import Path

from docx import Document
from mcp.server.fastmcp import FastMCP
from mcp.types import ToolAnnotations
from openpyxl import Workbook
from openpyxl.chart import BarChart, Reference
from pptx import Presentation
from pptx.util import Inches, Pt

LIMIT = 8 << 20
MAX_TEXT_CHARS = 500_000
WRITE = ToolAnnotations(readOnlyHint=False, destructiveHint=False, openWorldHint=False)

BULLETS = "List Bullet"
GRID = "Table Grid"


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
            or (path.parent != Path(".") and not re.fullmatch(r"mote-upload-[0-9a-f-]{36}", path.parent.as_posix()))):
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
    table.style = GRID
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


def _text(value: object, label: str, limit: int, *, required: bool = False) -> str:
    if not isinstance(value, str):
        raise ValueError(f"{label} must be a string")
    if required and not value.strip():
        raise ValueError(f"{label} is required")
    if len(value) > limit or "\x00" in value:
        raise ValueError(f"{label} exceeds {limit} characters or contains NUL")
    return value


def _list(value: object, label: str, max_items: int) -> list:
    if value is None:
        return []
    if not isinstance(value, list) or len(value) > max_items:
        raise ValueError(f"{label} must be a list of at most {max_items} items")
    return value


def _filename(value: object, default: str, ext: str) -> str:
    name = (value if isinstance(value, str) else "").strip() or default
    if not name.lower().endswith(ext):
        if Path(name).suffix:
            raise ValueError(f"expected a {ext} filename")
        name += ext
    if (len(name) > 160 or name.startswith(".") or "/" in name or "\\" in name
            or not name.isprintable() or name in {".", ".."}):
        raise ValueError(f"invalid {ext} filename")
    return name


def _output_dir(root: Path, prefix: str) -> Path:
    return Path(tempfile.mkdtemp(dir=root, prefix=prefix))


def create_docx(root: Path, title: str, paragraphs: list[str] | None = None,
                bullets: list[str] | None = None, tables: list[list[list[str]]] | None = None,
                source: str = "", filename: str = "report.docx") -> str:
    title = _text(title, "title", 300, required=True)
    source = _text(source, "source", 500)
    name = _filename(filename, "report.docx", ".docx")
    paras = _list(paragraphs, "paragraphs", 200)
    bullets = _list(bullets, "bullets", 300)
    tables = _list(tables, "tables", 20)
    total = len(title) + len(source)
    doc = Document()
    doc.add_heading(title, 0)
    if source:
        doc.add_paragraph(f"来源 {source}")
    for item in paras:
        text = _text(item, "paragraph", 8000)
        total += len(text)
        doc.add_paragraph(text)
    for item in bullets:
        text = _text(item, "bullet", 1000)
        total += len(text)
        doc.add_paragraph(text, style=BULLETS)
    for table_index, table in enumerate(tables):
        rows = _list(table, f"table[{table_index}]", 200)
        if not rows:
            continue
        width = None
        parsed: list[list[str]] = []
        for row_index, row in enumerate(rows):
            cells = _list(row, f"table[{table_index}][{row_index}]", 30)
            if width is None:
                width = len(cells)
            if not cells or len(cells) != width:
                raise ValueError("table rows must be non-empty and rectangular")
            values = []
            for cell in cells:
                value = _text(cell, "table cell", 1000)
                total += len(value)
                values.append(value)
            parsed.append(values)
        if total > MAX_TEXT_CHARS:
            raise ValueError("document text exceeds limit")
        out_table = doc.add_table(rows=0, cols=width or 0)
        out_table.style = GRID
        for r, values in enumerate(parsed):
            cells = out_table.add_row().cells
            for c, value in enumerate(values):
                cells[c].text = value
                if r == 0:
                    for paragraph in cells[c].paragraphs:
                        for run in paragraph.runs:
                            run.bold = True
    if total > MAX_TEXT_CHARS:
        raise ValueError("document text exceeds limit")
    out = _output_dir(root, "document-")
    try:
        doc.save(out / name)
    except Exception:
        shutil.rmtree(out)
        raise
    return f"{out.name}/{name}"


def _parse_slides(slides: object) -> list[tuple[str, list[str], str]]:
    items = _list(slides, "slides", 100)
    parsed: list[tuple[str, list[str], str]] = []
    total = 0
    for index, item in enumerate(items):
        if not isinstance(item, dict) or set(item) - {"title", "bullets", "notes"}:
            raise ValueError(f"slide[{index}] must have title, bullets and optional notes")
        title = _text(item.get("title", ""), f"slide[{index}].title", 200)
        bullets = [_text(b, f"slide[{index}].bullet", 500) for b in _list(item.get("bullets"), f"slide[{index}].bullets", 20)]
        notes = _text(item.get("notes", ""), f"slide[{index}].notes", 4000)
        total += len(title) + len(notes) + sum(map(len, bullets))
        if total > MAX_TEXT_CHARS:
            raise ValueError("presentation text exceeds limit")
        parsed.append((title, bullets, notes))
    return parsed


def create_pptx(root: Path, title: str, slides: list[dict] | None = None,
                filename: str = "presentation.pptx") -> str:
    title = _text(title, "title", 300, required=True)
    name = _filename(filename, "presentation.pptx", ".pptx")
    parsed = _parse_slides(slides)
    prs = Presentation()
    prs.slide_width = Inches(13.333)
    prs.slide_height = Inches(7.5)
    blank = prs.slide_layouts[6]

    cover = prs.slides.add_slide(blank)
    box = cover.shapes.add_textbox(Inches(0.8), Inches(2.3), Inches(11.7), Inches(1.6))
    frame = box.text_frame
    frame.word_wrap = True
    frame.text = title
    for paragraph in frame.paragraphs:
        for run in paragraph.runs:
            run.font.size = Pt(40)
            run.font.bold = True

    for slide_title, bullets, notes in parsed:
        slide = prs.slides.add_slide(blank)
        heading = slide.shapes.add_textbox(Inches(0.8), Inches(0.5), Inches(11.7), Inches(1.0))
        heading_frame = heading.text_frame
        heading_frame.word_wrap = True
        heading_frame.text = slide_title
        for paragraph in heading_frame.paragraphs:
            for run in paragraph.runs:
                run.font.size = Pt(28)
                run.font.bold = True
        if bullets:
            body = slide.shapes.add_textbox(Inches(0.9), Inches(1.8), Inches(11.5), Inches(5.0))
            body_frame = body.text_frame
            body_frame.word_wrap = True
            for i, bullet in enumerate(bullets):
                paragraph = body_frame.paragraphs[0] if i == 0 else body_frame.add_paragraph()
                paragraph.text = "• " + bullet
                paragraph.space_after = Pt(8)
                for run in paragraph.runs:
                    run.font.size = Pt(20)
        if notes:
            slide.notes_slide.notes_text_frame.text = notes
    out = _output_dir(root, "slides-")
    try:
        prs.save(out / name)
    except Exception:
        shutil.rmtree(out)
        raise
    return f"{out.name}/{name}"


def _number(value: object, label: str) -> float:
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise ValueError(f"{label} must be numeric")
    number = float(value)
    if not math.isfinite(number) or abs(number) > 10**12:
        raise ValueError(f"{label} must be finite and within 1e12")
    return number


def create_chart(root: Path, kind: str, title: str, categories: list[str],
                 series: list[dict], filename: str = "chart.png") -> str:
    kind = kind.strip().lower()
    if kind not in {"bar", "line", "pie"}:
        raise ValueError("kind must be bar, line or pie")
    title = _text(title, "title", 200)
    cats = [_text(c, "category", 80) for c in _list(categories, "categories", 60)]
    if not cats:
        raise ValueError("categories must not be empty")
    series_list = _list(series, "series", 8)
    if not series_list:
        raise ValueError("series must not be empty")
    parsed: list[tuple[str, list[float]]] = []
    for index, item in enumerate(series_list):
        if not isinstance(item, dict):
            raise ValueError(f"series[{index}] must be an object")
        name = _text(item.get("name", f"series {index + 1}"), f"series[{index}].name", 80)
        values = _list(item.get("values"), f"series[{index}].values", len(cats))
        if len(values) != len(cats):
            raise ValueError("each series needs exactly one numeric value per category")
        numbers = [_number(v, f"series[{index}].values") for v in values]
        if kind == "pie" and any(v < 0 for v in numbers):
            raise ValueError("pie values must be nonnegative")
        parsed.append((name, numbers))
    if kind == "pie" and len(parsed) != 1:
        raise ValueError("pie charts accept exactly one series")
    name = _filename(filename, "chart.png", ".png")
    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt
    from matplotlib import font_manager
    available = {font.name for font in font_manager.fontManager.ttflist}
    for candidate in ("PingFang SC", "Hiragino Sans GB", "Heiti SC", "Noto Sans CJK SC",
                      "Noto Sans SC", "WenQuanYi Zen Hei", "Microsoft YaHei", "SimHei",
                      "Arial Unicode MS"):
        if candidate in available:
            plt.rcParams["font.sans-serif"] = [candidate, *plt.rcParams.get("font.sans-serif", [])]
            plt.rcParams["axes.unicode_minus"] = False
            break
    warnings.filterwarnings("ignore", message=r"Glyph .* missing from font.*")

    fig, ax = plt.subplots(figsize=(8, 4.8), dpi=150)
    try:
        indices = list(range(len(cats)))
        if kind == "pie":
            ax.pie(parsed[0][1], labels=cats, autopct="%1.1f%%", startangle=90)
            ax.axis("equal")
        elif kind == "bar":
            width = 0.8 / len(parsed)
            for i, (series_name, values) in enumerate(parsed):
                offset = (i - (len(parsed) - 1) / 2) * width
                ax.bar([x + offset for x in indices], values, width=width, label=series_name)
            ax.set_xticks(indices, cats)
            ax.grid(axis="y", alpha=0.3)
            ax.legend()
        else:
            for series_name, values in parsed:
                ax.plot(indices, values, marker="o", label=series_name)
            ax.set_xticks(indices, cats)
            ax.grid(axis="y", alpha=0.3)
            ax.legend()
        if len(cats) > 6:
            ax.tick_params(axis="x", labelrotation=30)
        if title:
            ax.set_title(title)
        fig.tight_layout()
        out = _output_dir(root, "chart-")
        try:
            fig.savefig(out / name, format="png")
        except Exception:
            shutil.rmtree(out)
            raise
    finally:
        plt.close(fig)
    return f"{out.name}/{name}"


def main(root: Path) -> None:
    server = FastMCP("office")

    @server.tool(annotations=WRITE)
    def settlement(source: str) -> str:
        """Generate an XLSX chart and DOCX report for a UTF-8 workspace CSV (team,amount,status). Sum paid including refunds, exclude pending. Returns two paths for publish_artifact."""
        return render(root, source)

    @server.tool(annotations=WRITE)
    def docx(title: str, paragraphs: list[str] | None = None, bullets: list[str] | None = None,
             tables: list[list[list[str]]] | None = None, source: str = "",
             filename: str = "report.docx") -> str:
        """Create a DOCX report with headings, paragraphs, bullet lists and tables in a new workspace directory. Returns the workspace-relative path for publish_artifact."""
        return create_docx(root, title, paragraphs, bullets, tables, source, filename)

    @server.tool(annotations=WRITE)
    def pptx(title: str, slides: list[dict] | None = None,
             filename: str = "presentation.pptx") -> str:
        """Create a PPTX deck with a cover slide and content slides (title, bullets, notes) in a new workspace directory. Returns the workspace-relative path for publish_artifact."""
        return create_pptx(root, title, slides, filename)

    @server.tool(annotations=WRITE)
    def chart(kind: str, title: str, categories: list[str], series: list[dict],
              filename: str = "chart.png") -> str:
        """Render a PNG bar, line or pie chart (series: [{name, values}]) in a new workspace directory. Returns the workspace-relative path for publish_artifact."""
        return create_chart(root, kind, title, categories, series, filename)

    server.run(transport="stdio")


if __name__ == "__main__":
    main(Path(sys.argv[1]).resolve(strict=True))
