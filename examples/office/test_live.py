import json
import os
from pathlib import Path
import sys
import tempfile
import unittest

from office import validate
from run import DATA


@unittest.skipUnless(os.getenv("GORU_LIVE_OFFICE") == "1", "paid live test")
class TestLiveOffice(unittest.TestCase):
    def test_upload_generate_publish_download(self):
        from test_http import serve
        with tempfile.TemporaryDirectory() as home, tempfile.TemporaryDirectory() as download:
            config = {"mcp_servers": {"office": {
                "command": sys.executable, "enabled": True, "require_confirmation": True,
                "args": ["-I", str(Path(__file__).with_name("server.py").resolve()), home]}}}
            Path(home, "config.json").write_text(json.dumps(config))
            with serve(home, live=True, mcp=True) as api:
                self.assertTrue(api.doctor()["mcp_servers"][0]["connected"])
                sid = api.create_session()["id"]
                item = api.upload(sid, "sales.csv", DATA.encode())
                prompt = (f"调用 mcp__office__settlement 处理 {item['path']}。"
                          "然后对工具返回的两个路径分别调用 publish_artifact 发布，完成后停止。不要运行其他工具。")
                trace = api.run_turn(sid, prompt)["trace"]
                self.assertEqual([(t["tool_name"], t["status"]) for t in trace["tools"]],
                                 [("mcp__office__settlement", "ok"), ("publish_artifact", "ok"),
                                  ("publish_artifact", "ok")])
            with serve(home) as api:
                outputs = {a["name"]: a["id"] for a in api.artifacts(sid) if a["kind"] == "output"}
                self.assertEqual(set(outputs), {"summary.xlsx", "report.docx"})
                for name, aid in outputs.items():
                    Path(download, name).write_bytes(api.download(sid, aid))
            self.assertTrue(validate(Path(download)))
