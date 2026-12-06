import unittest
from tasks.isbn import is_valid_isbn


class T(unittest.TestCase):
    def test_valid(self):
        for s in ("0-306-40615-2", "080442957X", "978-3-16-148410-0", "9780306406157", "3 598 21508 8"):
            self.assertTrue(is_valid_isbn(s), s)

    def test_invalid(self):
        for s in ("0-306-40615-3", "978-3-16-148410-1", "X804429570", "12345", "97803064061a7", ""):
            self.assertFalse(is_valid_isbn(s), s)
