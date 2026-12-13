from config import load
from transform import transform
from writer import write_output


def run(records, env):
    cfg = load(env)
    if not records:
        return "empty"
    last_error = None
    for _attempt in range(cfg["retries"] + 1):
        try:
            rendered = transform(records, cfg["mode"])
            write_output(cfg, rendered)
            return "ok"
        except OSError as exc:
            last_error = exc
    raise RuntimeError(f"failed after {cfg['retries']} retries: {last_error}")
