import json
import os
import threading
from concurrent.futures import ThreadPoolExecutor
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.error import HTTPError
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
def serve(home):
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    token = secrets.token_hex(24)
    env = dict(PATH=os.environ["PATH"], HOME=home, GORU_DATA_DIR=home, GORU_CONFIG_DIR=home,
               GORU_SERVE_TOKEN=token)
    env["DEEPSEEK_API_KEY"] = "local-fixture"
    args = [os.environ.get("GORU_TEST_BIN", "goru"), "serve", "--port", str(port),
            "--workspace", home, "--files", "--approval", "ask",
            "--provider", "deepseek", "--model", "deepseek-flash"]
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

    def test_duplicate_server(self):
        with tempfile.TemporaryDirectory() as home, serve(home):
            with self.assertRaisesRegex(RuntimeError, "server exited"):
                with serve(home):
                    self.fail("two workers serving the same workspace")

    def test_turns(self):
        with tempfile.TemporaryDirectory() as home, fixture(home), serve(home) as api:
            sessions = [api.create_session()["id"] for _ in range(2)]
            with ThreadPoolExecutor(2) as pool:
                runs = list(pool.map(lambda sid: api.run_turn(sid, "hello"), sessions))
            self.assertEqual([r["trace"]["session_id"] for r in runs], sessions)
            with self.assertRaises(HTTPError) as failure:
                api.run_turn(sessions[0], "fail")
            failure.exception.close()
            self.assertEqual(failure.exception.code, 500)

            for action in ("cancel", "deny", "approve"):
                sid = api.create_session()["id"]
                tid = api.run_turn(sid, "write", wait=False)["trace"]["turn_id"]
                pending = until(lambda: api.state(sid).get("pending_approvals"))
                if action == "cancel":
                    api.cancel(sid)
                else:
                    api.approve(pending[0]["payload"]["approval_id"], action == "approve")
                until(lambda: api.run_status(sid, tid)["status"] == "finished")
                self.assertEqual(Path(home, "out.txt").exists(), action == "approve")
                if action == "cancel":
                    self.assertEqual(api.run_status(sid, tid)["stop_reason"], "cancelled")


def until(check):
    deadline = time.monotonic() + 5
    while time.monotonic() < deadline:
        if value := check():
            return value
        time.sleep(0.03)
    raise TimeoutError("turn state did not change")


class Model(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        last = json.loads(self.rfile.read(int(self.headers["Content-Length"])))["messages"][-1]
        if last["content"] == "fail":
            self.send_error(400)
            return
        delta = {"content": "ok"}
        reason = "stop"
        if last["content"] == "write":
            reason = "tool_calls"
            delta = {"tool_calls": [{"index": 0, "id": "call_1", "type": "function",
                      "function": {"name": "write_file", "arguments": json.dumps(
                          {"path": "out.txt", "content": "ok"})}}]}
        frame = {"choices": [{"delta": delta, "finish_reason": reason}]}
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        self.wfile.write(f"data: {json.dumps(frame)}\n\ndata: [DONE]\n\n".encode())


@contextmanager
def fixture(home):
    with ThreadingHTTPServer(("127.0.0.1", 0), Model) as server:
        url = f"http://127.0.0.1:{server.server_port}"
        Path(home, "config.json").write_text(json.dumps({"profiles": {"deepseek": {"base_url": url}}}))
        thread = threading.Thread(target=server.serve_forever)
        thread.start()
        try:
            yield
        finally:
            server.shutdown()
            thread.join()


class TestAsyncHTTP(unittest.IsolatedAsyncioTestCase):
    async def test_queue_approval_replay(self):
        import asyncio
        from contextlib import aclosing
        from importlib.util import find_spec
        from goru_sdk import AsyncGoruHTTPClient

        if not find_spec("httpx"):
            self.skipTest("install goru-sdk[async]")
        with tempfile.TemporaryDirectory() as home, fixture(home), serve(home) as sync:
            async with AsyncGoruHTTPClient(sync.base_url, sync.bearer_token) as api:
                sid = (await api.create_session())["id"]
                file = await api.upload(sid, "销售.csv", b"one")
                self.assertEqual(await api.download(sid, file["id"]), b"one")
                # Cursor zero is live-only. Establish a replay position before
                # the approval can arrive, even on a fast local provider.
                await api.run_turn(sid, "hello", wait=True)
                start = (await api.state(sid))["last_seq"]
                self.assertGreater(start, 0)
                await api.run_turn(sid, "write")
                async with aclosing(api.stream_events(sid, str(start))) as stream:
                    while True:
                        event = await asyncio.wait_for(anext(stream), 5)
                        if event["type"] == "approval_required":
                            break
                cursor = event["seq"]
                next_run = await api.run_turn(sid, "hello", queue_mode="enqueue", idempotency_key="q1")
                tid = next_run["trace"]["turn_id"]
                drop = await api.run_turn(sid, "drop", queue_mode="enqueue")
                self.assertTrue(await api.withdraw(sid, drop["trace"]["turn_id"]))
                self.assertEqual([i["id"] for i in (await api.queue(sid))["followup"]], [tid])
                await api.approve(event["payload"]["approval_id"], False)
                async with aclosing(api.stream_events(sid, str(cursor))) as stream:
                    while True:
                        event = await asyncio.wait_for(anext(stream), 5)
                        self.assertGreater(event["seq"], cursor)
                        if event["type"] == "done" and event["turn_id"] == tid:
                            break
                self.assertEqual((await api.run_status(sid, tid))["status"], "finished")
                self.assertFalse(Path(home, "out.txt").exists())
