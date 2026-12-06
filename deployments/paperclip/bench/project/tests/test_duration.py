import unittest
from tasks.duration import parse_duration


class T(unittest.TestCase):
    def test_valid(self):
        self.assertEqual(parse_duration("45s"), 45)
        self.assertEqual(parse_duration("1h30m"), 5400)
        self.assertEqual(parse_duration(" 2d "), 172800)
        self.assertEqual(parse_duration("1d2h3m4s"), 93784)
        self.assertEqual(parse_duration("0m"), 0)

    def test_invalid(self):
        for bad in ("", "10", "5x", "1m1h", "1h1h", "h", "1.5h", "-1s"):
            with self.assertRaises(ValueError, msg=bad):
                parse_duration(bad)
