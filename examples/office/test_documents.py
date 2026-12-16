import json
import sys
import tempfile
import unittest
from pathlib import Path

from docx import Document
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client
from pptx import Presentation

from server import create_chart, create_docx, create_pptx


def doc_text(path: Path) -> str:
    doc = Document(path)
    body = "\n".join(p.text for p in doc.paragraphs)
    body += "\n" + "\n".join(c.text for table in doc.tables for row in table.rows for c in row.cells)
    return body


def slide_text(path: Path) -> str:
    prs = Presentation(path)
    parts = []
    for slide in prs.slides:
        for shape in slide.shapes:
            if shape.has_text_frame:
                parts.append(shape.text_frame.text)
        if slide.has_notes_slide:
            parts.append(slide.notes_slide.notes_text_frame.text)
    return "\n".join(parts)


class DocumentTest(unittest.TestCase):
    def test_create_docx_pptx_and_charts(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp).resolve()
            doc_path = create_docx(
                root, "季度报告", paragraphs=["收入增长 12%", "成本保持稳定"],
                bullets=["要点一", "要点二"],
                tables=[[["区域", "收入"], ["华东", "120"], ["华南", "100"]]],
                source="inputs/sales.xlsx", filename="quarterly.docx")
            self.assertTrue(doc_path.startswith("document-") and doc_path.endswith("/quarterly.docx"))
            body = doc_text(root / doc_path)
            for value in ("季度报告", "收入增长 12%", "要点一", "华东", "100", "inputs/sales.xlsx"):
                self.assertIn(value, body)

            deck_path = create_pptx(root, "业务复盘", [
                {"title": "概览", "bullets": ["收入增长", "成本稳定"], "notes": "讲稿备注"},
                {"title": "行动计划", "bullets": ["拓展华南"]},
            ], filename="review.pptx")
            self.assertTrue(deck_path.startswith("slides-") and deck_path.endswith("/review.pptx"))
            text = slide_text(root / deck_path)
            for value in ("业务复盘", "概览", "收入增长", "行动计划", "拓展华南", "讲稿备注"):
                self.assertIn(value, text)

            for kind in ("bar", "line", "pie"):
                chart_path = create_chart(root, kind, "月度趋势", ["一月", "二月", "三月"],
                                          [{"name": "收入", "values": [10, 20, 30]}], filename=f"{kind}.png")
                self.assertTrue(chart_path.startswith("chart-") and chart_path.endswith(f"/{kind}.png"))
                data = (root / chart_path).read_bytes()
                self.assertTrue(data.startswith(b"\x89PNG\r\n\x1a\n") and len(data) > 1000)

    def test_invalid_document_inputs(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp).resolve()
            with self.assertRaises(ValueError):
                create_docx(root, "")
            with self.assertRaises(ValueError):
                create_docx(root, "x", filename="../escape.docx")
            with self.assertRaises(ValueError):
                create_docx(root, "x", filename="report.txt")
            with self.assertRaises(ValueError):
                create_docx(root, "x", tables=[[["a", "b"], ["only-one"]]])
            with self.assertRaises(ValueError):
                create_pptx(root, "x", [{"title": "t", "unknown": 1}])
            with self.assertRaises(ValueError):
                create_pptx(root, "x", filename="deck.bin")
            with self.assertRaises(ValueError):
                create_chart(root, "radar", "t", ["a"], [{"name": "s", "values": [1]}])
            with self.assertRaises(ValueError):
                create_chart(root, "bar", "t", ["a", "b"], [{"name": "s", "values": [1]}])
            with self.assertRaises(ValueError):
                create_chart(root, "pie", "t", ["a", "b"], [{"name": "s", "values": [1, -2]}])
            with self.assertRaises(ValueError):
                create_chart(root, "bar", "t", ["a"], [{"name": "s", "values": [True]}])
            with self.assertRaises(ValueError):
                create_chart(root, "bar", "t", ["a"], [{"name": "s", "values": [1]}], filename=".hidden.png")


class TwentyMiBParityTest(unittest.IsolatedAsyncioTestCase):
    async def test_tui_and_web_paths_return_same_sum(self):
        target = 20 << 20
        header = b"id,amount\n"
        line = b"item-000001,1\n"
        rows = (target - len(header)) // len(line)
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            upload = root / "mote-upload-11111111-2222-3333-4444-555555555555"
            upload.mkdir()
            chunk = line * 10000
            for path in (root / "bulk.csv", upload / "bulk.csv"):
                with path.open("wb") as f:
                    f.write(header)
                    full, rest = divmod(rows, 10000)
                    for _ in range(full):
                        f.write(chunk)
                    f.write(line * rest)
                size = path.stat().st_size
                self.assertGreaterEqual(size, target)
                self.assertLess(size, target + len(line))
            params = StdioServerParameters(command=sys.executable,
                args=[str(Path(__file__).with_name("analysis_server.py").resolve()), tmp])
            async with stdio_client(params) as streams, ClientSession(*streams) as session:
                await session.initialize()

                async def total(path: str):
                    result = await session.call_tool("sum_column", {"path": path, "column": 2})
                    self.assertFalse(result.isError, result.content)
                    return json.loads(result.content[0].text)

                tui = await total("bulk.csv")
                web = await total("mote-upload-11111111-2222-3333-4444-555555555555/bulk.csv")
                self.assertEqual(tui, web)
                self.assertEqual((web["total"], web["count"], web["blanks"]), (str(rows), rows, 0))


class OfficeStdioTest(unittest.IsolatedAsyncioTestCase):
    async def test_generation_tools_are_exposed(self):
        with tempfile.TemporaryDirectory() as tmp:
            params = StdioServerParameters(command=sys.executable,
                args=[str(Path(__file__).with_name("server.py").resolve()), tmp])
            async with stdio_client(params) as streams, ClientSession(*streams) as session:
                await session.initialize()
                names = {tool.name for tool in (await session.list_tools()).tools}
                self.assertTrue({"docx", "pptx", "chart", "settlement"} <= names)
                result = await session.call_tool("chart", {
                    "kind": "bar", "title": "t", "categories": ["a"],
                    "series": [{"name": "s", "values": [1]}], "filename": "sample.png"})
                self.assertFalse(result.isError, result.content)
                path = result.content[0].text
                self.assertTrue(path.startswith("chart-") and path.endswith("/sample.png"))
                self.assertTrue((Path(tmp) / path).read_bytes().startswith(b"\x89PNG"))


if __name__ == "__main__":
    unittest.main()
