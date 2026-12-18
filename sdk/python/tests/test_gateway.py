from __future__ import annotations

import hashlib
import http.server
import json
import threading
import unittest
from pathlib import Path

from mote_sdk import MoteGatewayClient, MoteHTTPError


class GatewayState:
    def __init__(self) -> None:
        self.calls: list[tuple[str, str, dict[str, str]]] = []
        self.approved = threading.Event()
        self.finished = False
        self.upload: dict = {}
        self.put_auth: str | None = None
        self.signed_get_auth: str | None = None
        self.last_event_id: str | None = None


WORKSPACE = {
    "id": "w1",
    "tenant_id": "t1",
    "name": "acme",
    "status": "ready",
    "quotas": {"max_sessions": 50},
    "created_at": "2026-12-16T00:00:00Z",
    "updated_at": "2026-12-16T00:00:00Z",
}

SESSION = {
    "id": "s1",
    "title": "cloud",
    "workspace": "/workspace",
    "provider": "deepseek",
    "model": "deepseek-flash",
    "created_at": "2026-12-16T00:00:00Z",
    "updated_at": "2026-12-16T00:00:00Z",
}


def make_handler(state: GatewayState):
    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def _headers(self) -> dict[str, str]:
            return {key.lower(): value for key, value in self.headers.items()}

        def _body(self) -> bytes:
            length = int(self.headers.get("Content-Length") or 0)
            return self.rfile.read(length) if length else b""

        def _json(self, body: object, status: int = 200) -> None:
            raw = json.dumps(body).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def _event(self, seq: int, kind: str, payload: dict) -> None:
            event = {
                "seq": seq,
                "session_id": "s1",
                "turn_id": "turn-1",
                "timestamp": "2026-12-16T00:00:00Z",
                "type": kind,
                "payload": payload,
            }
            self.wfile.write(
                f"id: {seq}\nevent: {kind}\ndata: {json.dumps(event)}\n\n".encode("utf-8")
            )
            self.wfile.flush()

        def do_POST(self):
            path = self.path.split("?", 1)[0]
            state.calls.append(("POST", path, self._headers()))
            raw = self._body()
            try:
                body = json.loads(raw) if raw else {}
            except json.JSONDecodeError:
                body = {}
            if path == "/api/auth/register":
                self._json(
                    {
                        "token": "gw-token",
                        "user": {
                            "id": "u1",
                            "email": body.get("email"),
                            "name": body.get("name"),
                            "created_at": "2026-12-16T00:00:00Z",
                        },
                        "memberships": [
                            {
                                "user_id": "u1",
                                "tenant_id": "t1",
                                "role": "owner",
                                "tenant_name": "Acme",
                            }
                        ],
                    },
                    201,
                )
            elif path == "/api/auth/logout":
                self._json({"ok": True})
            elif path == "/api/tenants/t1/workspaces":
                self._json(WORKSPACE, 201)
            elif path == "/api/workspaces/w1/sessions":
                self._json(SESSION, 201)
            elif path == "/api/workspaces/w1/sessions/s1/fork":
                self._json({**SESSION, "id": "s2", **body}, 201)
            elif path == "/api/workspaces/w1/sessions/s1/prompt":
                self._json(
                    {
                        "session_id": "s1",
                        "trace": {
                            "turn_id": "turn-1",
                            "session_id": "s1",
                            "stop_reason": "",
                            "steps": 0,
                            "usage": {},
                        },
                    },
                    202,
                )
            elif path == "/api/workspaces/w1/approvals/appr-1":
                state.approved.set()
                self._json({"ok": True})
            elif path == "/api/workspaces/w1/sessions/s1/uploads/init":
                state.upload = body
                self._json(
                    {
                        "id": "f1",
                        "upload_url": "/api/object-upload/sig-put",
                        "expires_in": 600,
                        "max_bytes": body.get("size"),
                    },
                    201,
                )
            elif path == "/api/workspaces/w1/sessions/s1/uploads/f1/complete":
                self._json(
                    {
                        "id": "f1",
                        "workspace_id": "w1",
                        "session_id": "s1",
                        "name": state.upload.get("name"),
                        "kind": "input",
                        "size": state.upload.get("size"),
                        "sha256": state.upload.get("sha256"),
                        "status": "complete",
                        "created_at": "2026-12-16T00:00:00Z",
                    },
                    201,
                )
            elif path == "/api/workspaces/w1/files/f1/download-url":
                self._json({"url": "/api/object-download/sig-get", "expires_in": 600})
            else:
                self._json({"code": "unexpected", "error": f"unexpected {path}"}, 500)

        def do_PUT(self):
            path = self.path.split("?", 1)[0]
            headers = self._headers()
            state.calls.append(("PUT", path, headers))
            if path == "/api/object-upload/sig-put":
                state.put_auth = headers.get("authorization")
                raw = self._body()
                self._json(
                    {
                        "id": "f1",
                        "size": len(raw),
                        "sha256": state.upload.get("sha256"),
                        "status": "stored",
                    }
                )
            else:
                self._json({"code": "unexpected", "error": f"unexpected PUT {path}"}, 500)

        def do_GET(self):
            path = self.path.split("?", 1)[0]
            headers = self._headers()
            state.calls.append(("GET", path, headers))
            if path == "/api/auth/me":
                self._json(
                    {
                        "user": {
                            "id": "u1",
                            "email": "ada@example.com",
                            "created_at": "2026-12-16T00:00:00Z",
                        },
                        "memberships": [],
                    }
                )
            elif path == "/api/workspaces/w1":
                self._json(WORKSPACE)
            elif path == "/api/workspaces/w1/usage":
                self._json(
                    {
                        "workspace_id": "w1",
                        "sessions": 1,
                        "storage_bytes": 10,
                        "daily_prompts": 2,
                        "day": "2026-12-16",
                        "quotas": {"max_sessions": 50},
                    }
                )
            elif path == "/api/tenants/t1/workspaces":
                self._json({"workspaces": [WORKSPACE]})
            elif path == "/api/workspaces/w1/sessions/s1/state":
                self._json(
                    {"busy": False, "last_seq": 3, "pending_approvals": [], "pending_asks": []}
                )
            elif path == "/api/workspaces/w1/sessions/s1/runs/turn-1":
                self._json(
                    {
                        "turn_id": "turn-1",
                        "session_id": "s1",
                        "status": "finished" if state.finished else "running",
                        **({"stop_reason": "stop"} if state.finished else {}),
                        "created_at": "2026-12-16T00:00:00Z",
                    }
                )
            elif path == "/api/workspaces/w1/sessions/s1/traces":
                self._json(
                    {
                        "traces": [
                            {
                                "turn_id": "turn-1",
                                "session_id": "s1",
                                "provider": "deepseek",
                                "model": "deepseek-flash",
                                "user_input": "write",
                                "steps": 1,
                                "usage": {"input_tokens": 1, "output_tokens": 2},
                                "stop_reason": "stop",
                                "started_at": "2026-12-16T00:00:00Z",
                                "finished_at": "2026-12-16T00:00:01Z",
                                "duration_ms": 12,
                            }
                        ]
                    }
                )
            elif path == "/api/workspaces/w1/sessions/s1/messages":
                self._json(
                    {
                        "messages": [
                            {
                                "id": "m1",
                                "session_id": "s1",
                                "role": "assistant",
                                "content": "hi",
                                "created_at": "2026-12-16T00:00:00Z",
                            }
                        ],
                        "last_seq": 8,
                    }
                )
            elif path == "/api/workspaces/w1/sessions/s1/events":
                state.last_event_id = self.headers.get("Last-Event-ID")
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                self._event(
                    4,
                    "turn_start",
                    {"provider": "deepseek", "model": "deepseek-flash"},
                )
                self._event(
                    5,
                    "approval_required",
                    {
                        "approval_id": "appr-1",
                        "tool_name": "write_file",
                        "risk_level": "write",
                        "summary": "write out.txt",
                        "args": {"path": "out.txt"},
                    },
                )
                if not state.approved.wait(5):
                    return
                self._event(
                    6,
                    "approval_resolved",
                    {"approval_id": "appr-1", "approved": True, "always": False},
                )
                self._event(7, "text_delta", {"text": "hi"})
                self._event(
                    8,
                    "done",
                    {
                        "stop_reason": "stop",
                        "steps": 1,
                        "duration_ms": 12,
                        "usage": {"input_tokens": 1, "output_tokens": 2},
                    },
                )
                state.finished = True
            elif path == "/api/object-download/sig-get":
                state.signed_get_auth = headers.get("authorization")
                raw = b"cloud file"
                self.send_response(200)
                self.send_header("Content-Type", "application/octet-stream")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)
            elif path == "/api/workspaces/missing":
                self._json({"code": "not_found", "error": "workspace not found"}, 404)
            else:
                self._json({"code": "unexpected", "error": f"unexpected GET {path}"}, 500)

    return Handler


class TestGatewayClient(unittest.TestCase):
    def setUp(self):
        self.state = GatewayState()
        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), make_handler(self.state))
        self.thread = threading.Thread(target=self.server.serve_forever)
        self.thread.start()
        self.client = MoteGatewayClient(f"http://127.0.0.1:{self.server.server_port}")

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=3)

    def test_auth_workspace_streaming_and_signed_files(self):
        auth = self.client.register(
            "ada@example.com", "correct horse battery", name="Ada", tenant_name="Acme"
        )
        self.assertEqual(auth["token"], "gw-token")
        self.assertEqual(self.client.bearer_token, "gw-token")
        self.assertEqual(self.client.me()["user"]["email"], "ada@example.com")

        workspace = self.client.create_workspace("t1", "acme")
        self.assertEqual(workspace["id"], "w1")
        self.assertEqual(len(self.client.list_workspaces("t1")), 1)
        self.assertEqual(self.client.get_workspace("w1")["name"], "acme")
        self.assertEqual(self.client.usage("w1")["sessions"], 1)

        session = self.client.create_session("w1", "cloud")
        self.assertEqual(session["id"], "s1")
        branch = self.client.fork("w1", "s1", "m1", "branch")
        self.assertEqual((branch["id"], branch["message_id"], branch["title"]), ("s2", "m1", "branch"))

        approvals = []
        events = []

        def on_approval(request):
            approvals.append(request)
            return {"approved": True}

        result = self.client.run(
            "w1",
            "s1",
            "write",
            on_event=events.append,
            on_approval=on_approval,
            idempotency_key="idem-1",
        )
        self.assertEqual(len(approvals), 1)
        self.assertEqual(approvals[0]["tool_name"], "write_file")
        self.assertEqual(approvals[0]["session_id"], "s1")
        self.assertEqual(result.text, "hi")
        self.assertEqual(result.stop_reason, "stop")
        self.assertEqual(result.steps, 1)
        self.assertTrue(result.trace)
        self.assertTrue(any(e["type"] == "approval_required" for e in events))
        self.assertTrue(any(e["type"] == "done" for e in events))
        self.assertEqual(self.state.last_event_id, "3")
        prompt_call = next(
            call
            for call in self.state.calls
            if call[1] == "/api/workspaces/w1/sessions/s1/prompt"
        )
        self.assertEqual(prompt_call[2].get("authorization"), "Bearer gw-token")
        self.assertEqual(prompt_call[2].get("idempotency-key"), "idem-1")

        record = self.client.upload_signed("w1", "s1", "doc.txt", b"cloud file")
        self.assertEqual(record["id"], "f1")
        self.assertEqual(record["status"], "complete")
        self.assertEqual(record["size"], 10)
        self.assertEqual(
            record["sha256"], hashlib.sha256(b"cloud file").hexdigest()
        )
        self.assertIsNone(self.state.put_auth)

        download = self.client.download_url("w1", "f1")
        self.assertEqual(self.client.download_signed(download["url"]), b"cloud file")
        self.assertIsNone(self.state.signed_get_auth)

        with self.assertRaises(MoteHTTPError) as caught:
            self.client.get_workspace("missing")
        self.assertEqual(caught.exception.code, 404)
        self.assertEqual(caught.exception.error_code, "not_found")
        self.assertEqual(caught.exception.server_message, "workspace not found")

        self.client.logout()
        self.assertEqual(self.client.bearer_token, "")


if __name__ == "__main__":
    unittest.main()
