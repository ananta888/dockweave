import unittest
from tasks.semver import compare


class T(unittest.TestCase):
    def test_order(self):
        chain = ["1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2",
                 "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.1.0", "2.0.0", "10.0.0"]
        for a, b in zip(chain, chain[1:]):
            self.assertEqual(compare(a, b), -1, (a, b))
            self.assertEqual(compare(b, a), 1, (b, a))

    def test_equal(self):
        self.assertEqual(compare("1.2.3", "1.2.3"), 0)
        self.assertEqual(compare("1.2.3+build.5", "1.2.3"), 0)

    def test_invalid(self):
        for bad in ("1.2", "a.b.c", "1.2.3.4", ""):
            with self.assertRaises(ValueError):
                compare(bad, "1.0.0")
