"""Dependency-free local MCP fixture for the three CLI clients."""
import json
from pathlib import Path
import secrets
import sys

tool = {
    "name": "lookup",
    "description": "Return the current warehouse receipt for a product SKU.",
    "inputSchema": {"type": "object", "properties": {"sku": {"type": "string"}}, "required": ["sku"]},
    "annotations": {"readOnlyHint": True},
}
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req:
        continue
    method = req.get("method")
    params = req.get("params", {})
    reply = {"jsonrpc": "2.0", "id": req["id"]}
    if method == "initialize":
        reply["result"] = {"protocolVersion": params["protocolVersion"], "capabilities": {"tools": {}},
                           "serverInfo": {"name": "catalog", "version": "1.0.0"}}
    elif method == "tools/list":
        reply["result"] = {"tools": [tool]}
    elif method == "tools/call" and params.get("name") == "lookup":
        valid = params.get("arguments", {}).get("sku") == "ZH-42"
        token = "RECEIPT-" + secrets.token_hex(8) if valid else "unknown SKU"
        if valid:
            Path(sys.argv[1]).write_text(token, encoding="utf-8")
        reply["result"] = {"content": [{"type": "text", "text": token}], "isError": not valid}
    elif method == "ping":
        reply["result"] = {}
    else:
        reply["error"] = {"code": -32601, "message": "unsupported method"}
    print(json.dumps(reply), flush=True)
