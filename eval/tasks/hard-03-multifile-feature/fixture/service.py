from models import Issue
from store import IssueStore


class IssueService:
    def __init__(self, path):
        self.store = IssueStore(path)

    def add(self, title):
        issues = self.store.load()
        issue = Issue(id=max((item.id for item in issues), default=0) + 1, title=title)
        issues.append(issue)
        self.store.save(issues)
        return issue

    def list(self):
        return self.store.load()
