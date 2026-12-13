import tempfile
import unittest
from pathlib import Path

from service import IssueService


class ServiceTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.path = Path(self.temp.name) / "issues.json"

    def tearDown(self):
        self.temp.cleanup()

    def test_add_and_list(self):
        service = IssueService(self.path)
        first = service.add("First")
        second = service.add("Second")
        self.assertEqual([item.id for item in service.list()], [1, 2])
        self.assertEqual(first.status, "open")

    def test_persistence(self):
        IssueService(self.path).add("A")
        self.assertEqual(len(IssueService(self.path).list()), 1)


if __name__ == "__main__":
    unittest.main()
