# Go 与 Python SDK

## Go 嵌入

[Go SDK](../pkg/mote/sdk.go)提供会话创建、查询、历史消息、分支、压缩、回退和诊断。上传、产物列表和下载需要设置 `EnableFiles` 并保留内置工具。可运行的外部模块示例见 [SDK 测试](../pkg/mote/sdk_test.go)。

## Python 同步接入

需要 Python 3.10 或更高版本。在仓库根目录运行 `python -m pip install ./sdk/python`。同步客户端无额外运行时依赖。HTTP 示例连接默认本机服务，子进程示例从仓库根目录启动 `mote rpc`。按应用的部署方式选择其中一种。

```python
from mote_sdk import MoteHTTPClient, MoteSubprocessClient

# Option A: Drive `mote serve` over HTTP + SSE from FastAPI / Flask / Django
client = MoteHTTPClient("http://127.0.0.1:4096")
session = client.create_session(title="Support Agent")
res = client.run_turn(session["id"], "Analyze today's logs", wait=True)

# Option B: Embed `mote rpc` as a subprocess with a Python approval callback
with MoteSubprocessClient(binary="./bin/mote", on_approval=lambda req: req["risk_level"] == "read") as agent:
    sess = agent.create_session("Embedded Task")
    agent.run_turn(sess["id"], "Check repo status", on_event=print)
```

## Python 异步接入

在仓库根目录执行 `python -m pip install './sdk/python[async]'`。同步客户端仍可无依赖使用。同步 `run_turn` 默认等待完成，异步 `run_turn` 默认 `wait=False`。长连接提前退出时用 aclosing 释放连接。重连时传入最后成功处理的 seq。审批和提问可在另一协程调用 approve 和 answer。

```python
from contextlib import aclosing
from mote_sdk import AsyncMoteHTTPClient

async def submit(url, token, sid, prompt, key, cursor):
    async with AsyncMoteHTTPClient(url, token) as api:
        reply = await api.run_turn(sid, prompt, queue_mode="enqueue", idempotency_key=key)
        tid = reply["trace"]["turn_id"]
        async with aclosing(api.stream_events(sid, str(cursor))) as events:
            async for event in events:
                if event.get("turn_id") == tid and event["type"] == "done":
                    return await api.run_status(sid, tid)
```
