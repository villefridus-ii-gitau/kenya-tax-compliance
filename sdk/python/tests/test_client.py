import unittest
from kenya_tax_compliance import KenyaTaxClient


class TestKenyaTaxClientValidation(unittest.TestCase):
    def test_validation(self):
        with self.assertRaises(ValueError):
            KenyaTaxClient("bad-url")
        c = KenyaTaxClient("http://localhost:8094")
        with self.assertRaises(ValueError):
            c.calculate(-10, "B")
        with self.assertRaises(ValueError):
            c.suggest("")


if __name__ == "__main__":
    unittest.main()
