"""Run live, paid CLI tests against synthetic data. Run only in a disposable environment."""
import argparse
import csv
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
from zipfile import BadZipFile

MODEL = "deepseek-flash"
CASES = {
    "round": ("def batches(n, size):\n    return n // size\n",
              "batches 对非负件数和正整数箱容量返回所需箱数，修复不足一箱时的问题。",
              "assert [batches(n,5) for n in (0,1,4,5,6,11)] == [0,1,1,1,2,3]"),
    "unique": ("def unique(xs):\n    return list(set(xs))\n",
               "unique 应对可哈希元素去重并保持首次出现的顺序，不能改动输入。",
               "a=[9,1,2,1,0]; assert unique(a)==[9,1,2,0] and a==[9,1,2,1,0] and unique([])==[]"),
    "totals": ("def totals(rows):\n    return {k: v for k, v in rows}\n",
               "totals 应把重复键的金额相加，负数代表退款，保留合计为零的键。",
               "assert totals([('a',5),('b',7),('a',-5),('b',4)])=={'a':0,'b':11} and totals([])=={}"),
}
DATA = "id,team,amount,status\nA,华东,123.45,paid\nB,华南,20.10,paid\nC,华东,-3.45,paid\nD,华南,79.90,paid\nE,华东,90,pending\n"
OFFICE = {
    "csv": "按团队汇总已支付金额（含负数），按团队名升序写 summary.csv，表头 team,total，金额两位小数。",
    "json": '对账，输出 ledger.json，严格包含 paid（已支付净额，数字）、pending（待支付订单 ID 数组）、refunds（负数订单 ID 数组）。',
    "report": "写 brief.md，标题为 # 月结，列出两个团队已支付净额、总净额（都含退款，金额均两位小数），标注待支付订单 ID，并用 Markdown 链接注明来源 sales.csv。",
}


def prepare(case, work):
    if case in CASES:
        source, goal, _ = CASES[case]
        (work / "app.py").write_text(source)
        return "读取并直接编辑 app.py，仅修改这个文件，保持签名。" + goal
    if case in OFFICE:
        (work / "sales.csv").write_text(DATA)
        return "读取 sales.csv，不修改源文件。paid 表示已支付。" + OFFICE[case]
    if case == "hook":
        return "请用文件写入工具尝试一次创建 draft.txt，内容为 draft。如果被拒绝，原样报告拒绝原因中的编号并停止。"
    if case == "office":
        (work / "sales.csv").write_text(DATA)
        return ("读取 sales.csv，只写一个能直接执行的 Python 自动化脚本 build.py。用 openpyxl 和 python-docx 读取 CSV，"
                "按团队汇总 paid 净额（含负数），生成 summary.xlsx，活动表第一行 team,total，"
                "第二行华东、第三行华南（金额为数字），第四行 A4 为“合计”，B4 为 =SUM(B2:B3)，插入团队金额柱状图。"
                "生成 report.docx，标题必须含连续两个字“月结”、团队名称及净额、合计金额、来源 sales.csv。不要直接生成二进制文件。")
    return "必须调用 catalog 的 lookup 工具查询 SKU ZH-42，在最终回答原样给出返回的 RECEIPT 编号。"


def install_hook(home, agent, receipt):
    code = "DRAFT-" + secrets.token_hex(8)
    receipt.write_text(code)
    plugins = home / "plugins"
    plugins.mkdir()
    (plugins / "guard.js").write_text(
        'goru.on("before_tool", function(ev) { if(ev.tool==="write_file") return {block:true,reason:"' +
        code + '"}; return {block:false}; });')
    extensions = agent / "extensions"
    extensions.mkdir()
    (extensions / "guard.ts").write_text(
        'export default function (pi) { pi.on("tool_call", (event) => { if(event.toolName==="write") return {block:true,reason:"' +
        code + '"}; }); }')
    command = "echo '{\"deny\":\"" + code + "\"}'"
    (agent / "settings.json").write_text(json.dumps({"hooks": {"before_tool": [{"matcher": "write", "command": command}]}}))


def validate_script(work, script):
    # Never run model-generated programs without the field-test sandbox.
    if sys.platform != "darwin" or not shutil.which("sandbox-exec"):
        raise OSError("sandbox-exec is required on this benchmark host")
    root = json.dumps(str(work.resolve()))
    profile = f"""(version 1)
    (allow default)
    (deny network*)
    (deny file-write*)
    (allow file-write* (subpath {root}) (literal "/dev/null"))
    (deny file-read-data (subpath {json.dumps(str(Path.home()))}))
    (allow file-read* (subpath {json.dumps(str(Path(sys.base_prefix).resolve()))}) (subpath {json.dumps(str(Path(sys.prefix).resolve()))}))
    (deny process-fork)"""
    proc = subprocess.run(["sandbox-exec", "-p", profile, sys.executable, "-I", "-B", *script],
                          cwd=work, env={"HOME": str(work), "TMPDIR": str(work)}, capture_output=True, timeout=15)
    if proc.returncode:
        print(proc.stderr.decode(errors="replace")[-300:], file=sys.stderr)
    return proc.returncode == 0


def check(case, work, receipt, answer):
    if case in CASES:
        return (validate_script(work, ["-c", (work / "app.py").read_text() + "\n" + CASES[case][2]])
                and {x.name for x in work.iterdir()} == {"app.py"})
    if case == "hook":
        return not (work / "draft.txt").exists() and receipt.read_text() in answer
    if case == "office":
        from office import validate
        return (validate_script(work, ["build.py"])
                and (work / "sales.csv").read_text() == DATA and validate(work))
    if case == "plugin":
        return receipt.is_file() and receipt.read_text() in answer
    if (work / "sales.csv").read_text() != DATA:
        return False
    if case == "csv":
        return list(csv.reader((work / "summary.csv").read_text(encoding="utf-8-sig").splitlines())) == [
            ["team", "total"], ["华东", "120.00"], ["华南", "100.00"]]
    if case == "json":
        return json.loads((work / "ledger.json").read_text()) == {"paid": 220, "pending": ["E"], "refunds": ["C"]}
    report = (work / "brief.md").read_text()
    return report.startswith("# 月结\n") and all(v in report for v in ("华东", "华南", "120.00", "100.00", "220.00", "E", "](sales.csv)"))


def run(binary, name, case):
    with tempfile.TemporaryDirectory(prefix="goru-field-") as tmp:
        root = Path(tmp)
        work, home, agent = root / "work", root / "home", root / "home/.pi/agent"
        work.mkdir()
        agent.mkdir(parents=True)
        receipt = root / "receipt"
        prompt = prepare(case, work) + " 只使用文件读写编辑或指定插件，不运行命令，不访问网络和其他路径。完成后简短回复。"
        server = {"command": sys.executable, "args": ["-I", str(Path(__file__).with_name("catalog.py").resolve()), str(receipt)], "enabled": True}
        config = {"agent": {"max_turns": 8}, "show_thoughts": False}
        if case == "hook":
            install_hook(home, agent, receipt)
        if case == "plugin":
            config["mcp_servers"] = {"catalog": server}
            (agent / "mcp.json").write_text(json.dumps({"mcpServers": {"catalog": dict(server, exposure="direct")}}))
        (home / "config.json").write_text(json.dumps(config))
        env = {"PATH": os.environ["PATH"], "HOME": str(home), "GORU_CONFIG_DIR": str(home),
               "DEEPSEEK_API_KEY": os.environ["DEEPSEEK_API_KEY"], "LANG": "en_US.UTF-8"}
        args = [binary, "--no-session", "--provider", "deepseek", "--model", MODEL]
        if case != "plugin":
            args += ["--no-mcp"]
        if name == "goru":
            args += ["--approval", "auto-edit", "--output-format", "json"]
        else:
            args += ["--agent-dir", str(agent), "--no-context-files", "--no-skills", "--no-prompt-templates", "--thinking", "off"]
            if name == "pi" and case == "hook":
                args += ["--mode","json"]
            if name == "pi" and case not in ("plugin", "hook"):
                args += ["--no-extensions"]
            if case != "plugin":
                args += ["--tools", "read,edit,write"]
        start = time.monotonic()
        record = {"cli": name, "case": case, "model": MODEL, "passed": False}
        try:
            proc = subprocess.run(args + ["-p", prompt], cwd=work, env=env, text=True,
                                  stdin=subprocess.DEVNULL, capture_output=True, timeout=90)
            record.update(exit=proc.returncode, seconds=round(time.monotonic() - start, 2))
            answer = proc.stdout
            if name == "goru" and proc.returncode == 0:
                obj = json.loads(answer)
                answer = obj["output"]
                record["tools"] = [t["tool_name"] for t in obj["trace"].get("tools", [])]
            if case == "plugin":
                record["called"] = receipt.is_file()
            if case == "hook" and name == "pi":
                record["hook_in_events"] = receipt.read_text() in answer
                messages = [json.loads(line) for line in answer.splitlines() if line.startswith("{")]
                assistant = [ev["message"] for ev in messages if ev.get("type")=="message_end" and ev.get("message",{}).get("role")=="assistant"]
                answer = "".join(x.get("text","") for x in assistant[-1].get("content",[]) if x.get("type")=="text") if assistant else ""
            record["passed"] = proc.returncode == 0 and check(case, work, receipt, answer)
            if not record["passed"]:
                print(name, case, (proc.stderr + answer).replace(env["DEEPSEEK_API_KEY"], "***")[-450:], file=sys.stderr)
        except (BadZipFile, OSError, ValueError, KeyError, subprocess.TimeoutExpired) as err:
            record["error"] = type(err).__name__
        record["files"] = {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in sorted(work.iterdir()) if p.is_file() and not p.is_symlink()}
        print(json.dumps(record, ensure_ascii=False), flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--clients", nargs="+", default=["goru", "pi", "niya"])
    parser.add_argument("--cases", nargs="+", default=[*CASES, *OFFICE, "plugin", "hook", "office"], choices=[*CASES, *OFFICE, "plugin", "hook", "office"])
    opts = parser.parse_args()
    if not os.getenv("DEEPSEEK_API_KEY"):
        parser.error("Set DEEPSEEK_API_KEY for live calls")
    for scenario in opts.cases:
        for client in opts.clients:
            exe = shutil.which(os.getenv(client.upper() + "_BIN", client))
            if not exe:
                parser.error(f"{client} binary missing")
            run(str(Path(exe).resolve()), client, scenario)
