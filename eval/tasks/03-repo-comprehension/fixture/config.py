DEFAULTS = {
    "retries": 2,
    "output": "result.txt",
    "mode": "fast",
}


def load(env):
    cfg = dict(DEFAULTS)
    if "PIPELINE_RETRIES" in env:
        cfg["retries"] = int(env["PIPELINE_RETRIES"])
    if "PIPELINE_MODE" in env:
        cfg["mode"] = env["PIPELINE_MODE"]
    return cfg
