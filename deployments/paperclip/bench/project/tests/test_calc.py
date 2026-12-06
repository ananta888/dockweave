import unittest
from tasks.calc import evaluate


class T(unittest.TestCase):
    def test_values(self):
        cases = {"1+2*3": 7, "(1+2)*3": 9, "2*(3+4)-5/2": 11.5, "-3+5": 2, "-(2+3)*2": -10,
                 "8/4/2": 1, "10-4-3": 3, "1.5*2": 3, " 7 ": 7, "2*-3": -6}
        for expr, want in cases.items():
            self.assertAlmostEqual(evaluate(expr), want, msg=expr)

    def test_invalid(self):
        for bad in ("", "1+", "(1", "1)", "2**3", "1/0", "abc", "__import__('os')"):
            with self.assertRaises(ValueError, msg=bad):
                evaluate(bad)
