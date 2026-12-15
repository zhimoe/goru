"""Optional async HTTP transport for Python web servers."""
from __future__ import annotations

import json
from collections.abc import AsyncIterator
from typing import Any
from urllib.parse import quote, urlencode


def _session(sid: str, action: str) -> str:
    return f"/api/v1/sessions/{quote(sid, safe='')}/{action}"


class AsyncMoteHTTPClient:
    """Reuse one client per worker, closing it with async with or aclose()."""

    def __init__(self, base_url: str = "http://127.0.0.1:4096", bearer_token: str = "") -> None:
        try:
            import httpx
        except ImportError as exc:
            raise ImportError("Install mote-sdk[async] to use AsyncMoteHTTPClient") from exc
        headers = {"Authorization": f"Bearer {bearer_token}"} if bearer_token else {}
        self._client = httpx.AsyncClient(base_url=base_url.rstrip("/"), headers=headers,
                                        timeout=httpx.Timeout(600, connect=10), trust_env=False)

    async def __aenter__(self) -> AsyncMoteHTTPClient:
        return self

    async def __aexit__(self, *_: Any) -> None:
        await self.aclose()

    async def aclose(self) -> None:
        await self._client.aclose()

    async def _request(self, method: str, path: str, **options: Any) -> dict[str, Any]:
        response = await self._client.request(method, path, **options)
        response.raise_for_status()
        return response.json()

    async def doctor(self) -> dict:
        return await self._request("GET", "/api/v1/doctor")

    async def create_session(self, title: str = "") -> dict:
        return await self._request("POST", "/api/v1/sessions", json={"title": title})

    async def list_sessions(self) -> list[dict]:
        return (await self._request("GET", "/api/v1/sessions")).get("sessions") or []

    async def state(self, session_id: str) -> dict:
        return await self._request("GET", _session(session_id, "state"))

    async def run_turn(self, session_id: str, prompt: str, wait: bool = False,
                       output_schema: dict | None = None, *, idempotency_key: str = "",
                       images: list[dict] | None = None, queue_mode: str = "reject",
                       request_id: str = "") -> dict:
        headers = {}
        if idempotency_key:
            headers["Idempotency-Key"] = idempotency_key
        if request_id:
            headers["X-Request-ID"] = request_id
        body = dict(prompt=prompt, wait=wait, output_schema=output_schema,
                    images=images or [], queue_mode=queue_mode)
        return await self._request("POST", _session(session_id, "prompt"), json=body, headers=headers)

    async def run_status(self, session_id: str, turn_id: str) -> dict:
        return await self._request("GET", _session(session_id, "runs/" + quote(turn_id, safe="")))

    async def retry(self, session_id: str, turn_id: str, *, idempotency_key: str) -> dict:
        path = _session(session_id, "runs/" + quote(turn_id, safe="") + "/retry")
        return await self._request("POST", path, headers={"Idempotency-Key": idempotency_key})

    async def queue(self, session_id: str) -> dict:
        return await self._request("GET", _session(session_id, "queue"))

    async def withdraw(self, session_id: str, item_id: str) -> bool:
        path = _session(session_id, "queue/" + quote(item_id, safe=""))
        return (await self._request("DELETE", path))["removed"]

    async def cancel(self, session_id: str) -> dict:
        return await self._request("POST", _session(session_id, "cancel"))

    async def approve(self, approval_id: str, approved: bool, always_allow: bool = False) -> dict:
        return await self._request("POST", "/api/v1/approvals/" + quote(approval_id, safe=""),
                                   json=dict(approved=approved, always_allow=always_allow))

    async def answer(self, ask_id: str, answer: str) -> dict:
        return await self._request("POST", "/api/v1/asks/" + quote(ask_id, safe=""),
                                   json={"answer": answer})

    async def upload(self, session_id: str, name: str, content: bytes | AsyncIterator[bytes]) -> dict:
        path = _session(session_id, "uploads?" + urlencode({"name": name}))
        return await self._request("POST", path, content=content,
                                   headers={"Content-Type": "application/octet-stream"})

    async def register_input(self, session_id: str, path: str, sha256: str) -> dict:
        return await self._request("POST", _session(session_id, "uploads/register"),
                                   json=dict(path=path, sha256=sha256))

    async def artifacts(self, session_id: str) -> list[dict]:
        return (await self._request("GET", _session(session_id, "artifacts")))["artifacts"]

    async def download(self, session_id: str, artifact_id: str) -> bytes:
        path = _session(session_id, "artifacts/" + quote(artifact_id, safe=""))
        response = await self._client.get(path)
        response.raise_for_status()
        return response.content

    async def stream_events(self, session_id: str, last_event_id: str = "") -> AsyncIterator[dict]:
        """Resume via Last-Event-ID. Use contextlib.aclosing when breaking early."""
        headers = {"Accept": "text/event-stream"}
        if last_event_id:
            headers["Last-Event-ID"] = str(last_event_id)
        async with self._client.stream("GET", _session(session_id, "events"), headers=headers) as response:
            response.raise_for_status()
            data = []
            async for line in response.aiter_lines():
                if line.startswith("data:"):
                    data.append(line[5:].lstrip(" "))
                elif not line and data:
                    yield json.loads("\n".join(data))
                    data.clear()
