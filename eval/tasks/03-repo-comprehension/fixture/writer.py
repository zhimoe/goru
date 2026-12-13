from pathlib import Path


def write_output(cfg, text):
    path = Path(cfg["output"])
    path.write_text(text, encoding="utf-8")
