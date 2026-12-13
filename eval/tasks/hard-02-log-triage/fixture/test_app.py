import unittest

from app import build_order, parse_qty, process


class AppTest(unittest.TestCase):
    def test_parse_qty(self):
        self.assertEqual(parse_qty("3"), 3)

    def test_build_order(self):
        self.assertEqual(build_order({"sku": "A", "qty": "2"}), {"sku": "A", "qty": 2})

    def test_missing_sku(self):
        with self.assertRaises(ValueError):
            process({})


if __name__ == "__main__":
    unittest.main()
