import tempfile
import unittest
from decimal import Decimal
from pathlib import Path

from server import aggregate, render
from office import validate


class SettlementTest(unittest.TestCase):
    def test_report(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp).resolve()
            (root / "sales.csv").write_text(
                "team,amount,status\n华东,120.11,paid\n华南,100,paid\n华东,-0.11,paid\n华南,9,pending\n",
                encoding="utf-8")
            render(root, "sales.csv")
            self.assertTrue(validate(next(root.glob("settlement-*"))))
            with self.assertRaises(ValueError):
                render(root, "../sales.csv")

    def test_invalid_input(self):
        for row in ["=1+2,4,paid", "x,1.111,paid", "x,1,unknown", "x,NaN,paid", "x,4,pending"]:
            with self.subTest(row=row), self.assertRaises(ValueError):
                aggregate(f"team,amount,status\n{row}".encode())
        self.assertEqual(aggregate(b"team,amount,status\nx,1.01,paid\nx,-1.01,paid"), {"x": Decimal(0)})
