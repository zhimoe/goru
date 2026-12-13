import unittest

from pricing import price_a, price_b, price_c


class PricingTest(unittest.TestCase):
    def test_price_a(self):
        self.assertEqual(price_a(10), 12.0)

    def test_price_b(self):
        self.assertEqual(price_b(5), 6.0)

    def test_price_c(self):
        self.assertEqual(price_c(10, 0.2), 10.0)
        self.assertEqual(price_c(10, 0.5), 7.0)

    def test_negative(self):
        for call in (lambda: price_a(-1), lambda: price_b(-1), lambda: price_c(-1, 0.1)):
            with self.assertRaises(ValueError):
                call()


if __name__ == "__main__":
    unittest.main()
