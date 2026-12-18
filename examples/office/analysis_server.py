"""Read-only MCP example for a single trusted workspace."""
import csv
import io
import re
import sys
from contextlib import contextmanager
from decimal import Decimal
from itertools import islice
from pathlib import Path
from zipfile import ZipFile

from mcp.server.fastmcp import FastMCP
from mcp.types import ToolAnnotations
from openpyxl import load_workbook
from pypdf import PdfReader

LIMIT = 50 << 20
READ = ToolAnnotations(readOnlyHint=True, destructiveHint=False, openWorldHint=False)


@contextmanager
def source(root: Path, path: str):
    rel = Path(path)
    allowed = rel.parent in (Path("."), Path("inputs")) or re.fullmatch(
        r"mote-upload-[0-9a-f-]{36}", rel.parent.as_posix())
    file = root / rel
    if (not allowed or rel.name.startswith(".") or file.parent.is_symlink()
            or file.is_symlink() or not file.is_file() or not file.resolve().is_relative_to(root)):
        raise ValueError("expected workspace, inputs or uploaded file")
    kind = rel.suffix.lower()
    if kind not in (".csv", ".xlsx", ".pdf") or file.stat().st_size > LIMIT:
        raise ValueError("expected CSV, XLSX or PDF up to 50 MiB")
    with file.open("rb") as stream:
        yield kind, stream


@contextmanager
def table(kind, stream, sheet):
    if kind == ".csv":
        if sheet:
            raise ValueError("CSV has no sheet name")
        with io.TextIOWrapper(stream, encoding="utf-8-sig", newline="") as text:
            yield [], "", csv.reader(text, strict=True)
    elif kind == ".xlsx":
        with ZipFile(stream) as archive:
            if sum(entry.file_size for entry in archive.infolist()) > 256 << 20:
                raise ValueError("expanded workbook exceeds 256 MiB")
        book = load_workbook(stream, read_only=True, data_only=True, keep_links=False)
        try:
            ws = book[sheet] if sheet else book.worksheets[0]
            yield book.sheetnames, ws.title, ws.iter_rows(values_only=True)
        finally:
            book.close()
    else:
        raise ValueError("expected CSV or XLSX")


def preview(rows, start, count):
    result = []
    truncated = False
    window = islice(rows, start - 1, start + count)
    for row in islice(window, count):
        cells = ["" if v is None else str(v) for v in row[:24]]
        truncated |= len(row) > 24 or any(len(v) > 128 for v in cells)
        result.append([v[:128] for v in cells])
    return {"start": start, "rows": result, "cells_truncated": truncated,
            "next_start": start + count if next(window, None) is not None else None}


def build(root: Path):
    server = FastMCP("file-analysis")

    @server.tool(annotations=READ)
    def inspect_file(path: str) -> dict:
        """Inspect a workspace PDF, UTF-8 CSV or XLSX before reading a range."""
        with source(root, path) as (kind, stream):
            info = {"type": kind[1:], "bytes": stream.seek(0, 2)}
            stream.seek(0)
            if kind == ".pdf":
                return dict(info, pages=len(PdfReader(stream).pages))
            with table(kind, stream, "") as (names, title, rows):
                return dict(info, sheets=names[:100], sheet_count=len(names), sheet=title,
                            **preview(rows, 1, 3))

    @server.tool(annotations=READ)
    def read_spreadsheet(path: str, sheet: str = "", start: int = 1, count: int = 10) -> dict:
        """Read 1-20 rows, 1-based, first 24 columns. Continue at next_start if present. XLSX uses cached values."""
        if start < 1 or not 1 <= count <= 20:
            raise ValueError("invalid row range")
        with source(root, path) as (kind, stream), table(kind, stream, sheet) as (_, title, rows):
            return dict(sheet=title, **preview(rows, start, count))

    @server.tool(annotations=READ)
    def sum_column(path: str, column: int, sheet: str = "", start: int = 2) -> dict:
        """Sum a 1-based decimal column from start through EOF. Skip blanks, reject nonnumbers."""
        if not 1 <= column <= 16384 or start < 1:
            raise ValueError("invalid column or start")
        total, count, blanks = Decimal(0), 0, 0
        with source(root, path) as (kind, stream), table(kind, stream, sheet) as (_, title, rows):
            for i, row in enumerate(islice(rows, start - 1, None), start):
                value = row[column - 1] if len(row) >= column else None
                if value in (None, ""):
                    blanks += 1
                    continue
                if not re.fullmatch(r"[+-]?[0-9]{1,12}(?:\.[0-9]{1,6})?", str(value)):
                    raise ValueError(f"expected decimal at row {i} (12 integer and 6 fractional digits max)")
                total += Decimal(str(value))
                count += 1
        return dict(sheet=title, column=column, start=start, count=count, blanks=blanks, total=str(total))

    @server.tool(annotations=READ)
    def read_pdf(path: str, page: int, offset: int = 0) -> dict:
        """Read up to 4000 characters from a 1-based PDF page. Continue at next_offset if present. No OCR."""
        with source(root, path) as (kind, stream):
            if kind != ".pdf" or page < 1 or offset < 0:
                raise ValueError("expected PDF and valid page/offset")
            pages = PdfReader(stream).pages
            if page > len(pages):
                raise ValueError("page out of range")
            text = pages[page - 1].extract_text() or ""
            if offset > len(text):
                raise ValueError("offset out of range")
            end = offset + 4000
            return dict(page=page, offset=offset, text=text[offset:end],
                        more=len(text) > end, next_offset=end if end < len(text) else None)

    return server


if __name__ == "__main__":
    build(Path(sys.argv[1]).resolve(strict=True)).run(transport="stdio")
