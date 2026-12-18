import json
import sys
import tempfile
import unittest
from pathlib import Path

from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client
from openpyxl import Workbook
from pypdf import PdfWriter


class AnalysisTest(unittest.IsolatedAsyncioTestCase):
    async def test_stdio(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "inputs").mkdir()
            (root / "inputs/sales.csv").write_text("id,amount\nA,12.1\nB,-2.05\nC,\n", encoding="utf-8")
            (root / "wide.csv").write_text("x" * 129 + "\nb\n", encoding="utf-8")
            book = Workbook()
            book.active.append(["header"])
            book.create_sheet("销售").append([1, 12])
            book.save(root / "test.xlsx")
            pdf = PdfWriter()
            for _ in range(2):
                pdf.add_blank_page(width=100, height=100)
            pdf.write(root / "test.pdf")
            params = StdioServerParameters(command=sys.executable,
                args=[str(Path(__file__).with_name("analysis_server.py").resolve()), tmp])
            async with stdio_client(params) as streams, ClientSession(*streams) as session:
                await session.initialize()

                async def call(name, path, **args):
                    result = await session.call_tool(name, dict(path=path, **args))
                    self.assertFalse(result.isError, result.content)
                    return json.loads(result.content[0].text)

                info = await call("inspect_file", "test.xlsx")
                self.assertEqual(info["sheets"], ["Sheet", "销售"])
                rows = await call("read_spreadsheet", "test.xlsx", sheet="销售", count=1)
                self.assertEqual(rows["rows"], [["1", "12"]])
                total = await call("sum_column", "inputs/sales.csv", column=2)
                self.assertEqual((total["total"], total["blanks"]), ("10.05", 1))
                self.assertEqual((await call("inspect_file", "test.pdf"))["pages"], 2)
                self.assertEqual((await call("read_pdf", "test.pdf", page=2))["page"], 2)
                first = await call("read_spreadsheet", "wide.csv", count=1)
                self.assertTrue(first["cells_truncated"])
                self.assertEqual(first["next_start"], 2)
                last = await call("read_spreadsheet", "wide.csv", start=first["next_start"], count=1)
                self.assertEqual(last["rows"], [["b"]])
                self.assertIsNone(last["next_start"])
                self.assertFalse(last["cells_truncated"])
                self.assertIsNone((await call("read_pdf", "test.pdf", page=1))["next_offset"])
                for page, offset in ((0, 0), (3, 0), (1, -1), (1, 1)):
                    result = await session.call_tool("read_pdf", dict(path="test.pdf", page=page, offset=offset))
                    self.assertTrue(result.isError)
                for path in ("../test.xlsx", "inputs/../test.xlsx", ".hidden.csv"):
                    result = await session.call_tool("inspect_file", {"path": path})
                    self.assertTrue(result.isError)
