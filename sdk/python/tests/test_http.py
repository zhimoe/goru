import os
import secrets
import socket
import subprocess
import tempfile
import time
import unittest
from contextlib import contextmanager
from urllib.error import URLError

from goru_sdk import GoruHTTPClient


@contextmanager
def serve(home, live=False, mcp=False):
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    token = secrets.token_hex(24)
    env = dict(PATH=os.environ["PATH"], HOME=home, GORU_DATA_DIR=home, GORU_CONFIG_DIR=home,
               GORU_SERVE_TOKEN=token)
    if live:
        env["DEEPSEEK_API_KEY"] = os.environ["DEEPSEEK_API_KEY"]
    args = [os.environ.get("GORU_TEST_BIN", "goru"), "serve", "--port", str(port),
            "--workspace", home, "--files", "--approval", "auto-edit",
            "--provider", "deepseek", "--model", "deepseek-flash"]
    if not mcp:
        args.append("--no-mcp")
    client = GoruHTTPClient(f"http://127.0.0.1:{port}", token)
    with subprocess.Popen(args, env=env, stdout=subprocess.DEVNULL) as proc:
        try:
            for _ in range(100):
                if proc.poll() is not None:
                    raise RuntimeError("server exited before ready")
                try:
                    if client.doctor()["files_enabled"]:
                        break
                except URLError:
                    time.sleep(0.05)
            else:
                raise TimeoutError("server never became ready")
            yield client
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()


class TestHTTP(unittest.TestCase):
    def test_restart(self):
        with tempfile.TemporaryDirectory() as home:
            with serve(home) as api:
                sid = api.create_session("test")["id"]
                item = api.upload(sid, "测试 +.csv", b"first\x00")
                self.assertFalse(api.state(sid)["busy"])
            with serve(home) as api:
                self.assertEqual(api.artifacts(sid), [item])
                self.assertEqual(api.download(sid, item["id"]), b"first\x00")

    @unittest.skipUnless(os.getenv("GORU_LIVE_WEB") == "1", "paid live test")
    def test_live_report(self):
        with tempfile.TemporaryDirectory() as home:
            with serve(home, live=True) as api:
                sid = api.create_session()["id"]
                item = api.upload(sid, "sales.csv", b"amount,status\n17,paid\n-4,paid\n7,pending\n")
                prompt = (f"用 read_file 读取 {item['path']}，只合计 paid（含负数）。"
                          "用 write_file 写 result.csv，表头 total，第二行只写整数。"
                          "调用 publish_artifact 发布该文件后结束。不要执行命令。")
                tid = api.run_turn(sid, prompt, wait=False)["trace"]["turn_id"]
                deadline = time.monotonic() + 90
                while api.run_status(sid, tid)["status"] == "running":
                    if time.monotonic() > deadline:
                        self.fail("turn timeout")
                    time.sleep(0.25)
            with serve(home) as api:
                self.assertEqual(api.run_status(sid, tid)["status"], "finished")
                outputs = [a for a in api.artifacts(sid) if a["kind"] == "output"]
                self.assertEqual([a["name"] for a in outputs], ["result.csv"])
                self.assertEqual(api.download(sid, outputs[0]["id"]).splitlines(), [b"total", b"13"])
