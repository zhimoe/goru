import json
from pathlib import Path

from models import Issue


class IssueStore:
    def __init__(self, path):
        self.path = Path(path)

    def load(self):
        if not self.path.exists():
            return []
        rows = json.loads(self.path.read_text(encoding="utf-8"))
        return [Issue(**row) for row in rows]

    def save(self, issues):
        self.path.write_text(
            json.dumps([issue.to_dict() for issue in issues], ensure_ascii=False),
            encoding="utf-8",
        )
