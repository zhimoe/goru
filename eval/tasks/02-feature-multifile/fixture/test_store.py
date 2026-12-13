import unittest

from store import Store, StoreError


class StoreTest(unittest.TestCase):
    def test_add_accumulates(self):
        store = Store()
        store.add("apple", 2, 1.5)
        store.add("apple", 3, 1.75)
        self.assertEqual(store.quantity("apple"), 5)

    def test_invalid_qty(self):
        with self.assertRaises(StoreError):
            Store().add("x", 0, 1.0)

    def test_unknown_quantity(self):
        self.assertEqual(Store().quantity("ghost"), 0)


if __name__ == "__main__":
    unittest.main()
