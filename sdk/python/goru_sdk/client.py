from __future__ import annotations

import json
import subprocess
import threading
import urllib.error
import urllib.request
from dataclasses import dataclass
from typing import Any, Callable, Iterator


@dataclass
class ApprovalDecision:
    approved: bool
    always_allow: bool = False
    reason: str = ""


class GoruSubprocessClient:
    """Drives `goru rpc` over bidirectional JSON-RPC 2.0 stdio.

    Ideal for embedding Goru directly inside Python business agents, scripts,
    or worker processes with custom Python `on_approval` and `on_ask` callbacks.
    """

    def __init__(
        self,
        binary: str = "goru",
        extra_args: list[str] | None = None,
        cwd: str | None = None,
        on_approval: Callable[[dict[str, Any]], ApprovalDecision | bool] | None = None,
        on_ask: Callable[[dict[str, Any]], str] | None = None,
    ) -> None:
        cmd = [binary, "rpc", *(extra_args or [])]
        self._proc = subprocess.Popen(
            cmd,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            cwd=cwd,
            text=True,
            bufsize=1,
        )
        self._on_approval = on_approval
        self._on_ask = on_ask
        self._lock = threading.Lock()
        self._next_id = 0
        self._pending: dict[str, tuple[threading.Event, dict[str, Any]]] = {}
        self._event_callbacks: list[Callable[[dict[str, Any]], None]] = []
        self._reader = threading.Thread(target=self._read_loop, daemon=True)
        self._reader.start()

    def _send(self, payload: dict[str, Any]) -> None:
        payload["jsonrpc"] = "2.0"
        line = json.dumps(payload) + "\n"
        with self._lock:
            assert self._proc.stdin is not None
            self._proc.stdin.write(line)
            self._proc.stdin.flush()

    def _read_loop(self) -> None:
        assert self._proc.stdout is not None
        for raw in self._proc.stdout:
            raw = raw.strip()
            if not raw:
                continue
            try:
                msg = json.loads(raw)
            except json.JSONDecodeError:
                continue

            # Notification: streaming agent event
            if msg.get("method") == "event":
                ev = (msg.get("params") or {}).get("event", {})
                for cb in list(self._event_callbacks):
                    cb(ev)
                continue

            # Server -> Client callback: approval.request
            if msg.get("method") == "approval.request" and "id" in msg:
                dec = ApprovalDecision(approved=False, reason="no approval callback registered")
                if self._on_approval is not None:
                    res = self._on_approval(msg.get("params") or {})
                    if isinstance(res, bool):
                        dec = ApprovalDecision(approved=res)
                    else:
                        dec = res
                self._send(
                    {
                        "id": msg["id"],
                        "result": {
                            "approved": dec.approved,
                            "always_allow": dec.always_allow,
                            "reason": dec.reason,
                        },
                    }
                )
                continue

            # Server -> Client callback: ask.request
            if msg.get("method") == "ask.request" and "id" in msg:
                ans = ""
                if self._on_ask is not None:
                    ans = self._on_ask(msg.get("params") or {})
                self._send({"id": msg["id"], "result": {"answer": ans}})
                continue

            # Response to client RPC call
            req_id = str(msg.get("id", ""))
            with self._lock:
                waiter = self._pending.pop(req_id, None)
            if waiter is not None:
                ev_obj, holder = waiter
                holder.update(msg)
                ev_obj.set()

    def call(self, method: str, params: dict[str, Any] | None = None, timeout: float = 600.0) -> Any:
        with self._lock:
            self._next_id += 1
            req_id = f"py-{self._next_id}"
            ev = threading.Event()
            holder: dict[str, Any] = {}
            self._pending[req_id] = (ev, holder)
        self._send({"id": req_id, "method": method, "params": params or {}})
        if not ev.wait(timeout):
            raise TimeoutError(f"goru rpc method {method} timed out")
        if "error" in holder and holder["error"]:
            raise RuntimeError(holder["error"].get("message", "rpc error"))
        return holder.get("result")

    def initialize(self) -> dict[str, Any]:
        return self.call("initialize")

    def create_session(self, title: str = "") -> dict[str, Any]:
        return self.call("session.create", {"title": title})

    def run_turn(
        self,
        session_id: str,
        prompt: str,
        on_event: Callable[[dict[str, Any]], None] | None = None,
    ) -> dict[str, Any]:
        if on_event is not None:
            self._event_callbacks.append(on_event)
        try:
            return self.call("turn.run", {"session_id": session_id, "prompt": prompt})
        finally:
            if on_event is not None and on_event in self._event_callbacks:
                self._event_callbacks.remove(on_event)

    def steer(self, session_id: str, instruction: str) -> dict[str, Any]:
        return self.call("turn.steer", {"session_id": session_id, "instruction": instruction})

    def cancel(self, session_id: str) -> dict[str, Any]:
        return self.call("turn.cancel", {"session_id": session_id})

    def doctor(self) -> dict[str, Any]:
        return self.call("doctor")

    def audit_list(self, session_id: str = "") -> list[dict[str, Any]]:
        res = self.call("audit.list", {"session_id": session_id})
        return res.get("audit_events") or []

    def close(self) -> None:
        if self._proc.stdin:
            self._proc.stdin.close()
        self._proc.terminate()
        try:
            self._proc.wait(timeout=3)
        except subprocess.TimeoutExpired:
            self._proc.kill()
        if self._proc.stdout:
            self._proc.stdout.close()
        if self._proc.stderr:
            self._proc.stderr.close()

    def __enter__(self) -> "GoruSubprocessClient":
        return self

    def __exit__(self, *_: Any) -> None:
        self.close()


class GoruHTTPClient:
    """Connects Python web apps (FastAPI / Flask / Django) to `goru serve` over HTTP + SSE."""

    def __init__(self, base_url: str = "http://127.0.0.1:4096", bearer_token: str = "") -> None:
        self.base_url = base_url.rstrip("/")
        self.bearer_token = bearer_token

    def _headers(self) -> dict[str, str]:
        h = {"Content-Type": "application/json"}
        if self.bearer_token:
            h["Authorization"] = f"Bearer {self.bearer_token}"
        return h

    def _request(self, method: str, path: str, body: dict[str, Any] | None = None) -> Any:
        data = json.dumps(body).encode("utf-8") if body is not None else None
        req = urllib.request.Request(
            f"{self.base_url}{path}",
            data=data,
            headers=self._headers(),
            method=method,
        )
        with urllib.request.urlopen(req, timeout=600) as resp:
            return json.loads(resp.read().decode("utf-8"))

    def doctor(self) -> dict[str, Any]:
        return self._request("GET", "/api/v1/doctor")

    def create_session(self, title: str = "") -> dict[str, Any]:
        return self._request("POST", "/api/v1/sessions", {"title": title})

    def list_sessions(self) -> list[dict[str, Any]]:
        return self._request("GET", "/api/v1/sessions").get("sessions") or []

    def run_turn(self, session_id: str, prompt: str, wait: bool = True) -> dict[str, Any]:
        return self._request(
            "POST",
            f"/api/v1/sessions/{session_id}/prompt",
            {"prompt": prompt, "wait": wait},
        )

    def steer(self, session_id: str, instruction: str) -> dict[str, Any]:
        return self._request("POST", f"/api/v1/sessions/{session_id}/steer", {"instruction": instruction})

    def cancel(self, session_id: str) -> dict[str, Any]:
        return self._request("POST", f"/api/v1/sessions/{session_id}/cancel", {})

    def approve(self, approval_id: str, approved: bool, always_allow: bool = False) -> dict[str, Any]:
        return self._request(
            "POST",
            f"/api/v1/approvals/{approval_id}",
            {"approved": approved, "always_allow": always_allow},
        )

    def traces(self, session_id: str) -> list[dict[str, Any]]:
        return self._request("GET", f"/api/v1/sessions/{session_id}/traces").get("traces") or []

    def audit(self, session_id: str = "", limit: int = 50) -> list[dict[str, Any]]:
        q = f"?limit={limit}" + (f"&session_id={session_id}" if session_id else "")
        return self._request("GET", f"/api/v1/audit{q}").get("audit_events") or []

    def stream_events(self, session_id: str, last_event_id: str = "") -> Iterator[dict[str, Any]]:
        headers = self._headers()
        headers["Accept"] = "text/event-stream"
        if last_event_id:
            headers["Last-Event-ID"] = last_event_id
        req = urllib.request.Request(
            f"{self.base_url}/api/v1/sessions/{session_id}/events",
            headers=headers,
            method="GET",
        )
        with urllib.request.urlopen(req, timeout=None) as resp:
            for raw in resp:
                line = raw.decode("utf-8", errors="replace").strip()
                if line.startswith("data:"):
                    payload = line[5:].strip()
                    if payload:
                        yield json.loads(payload)
