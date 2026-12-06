import unittest
from tasks.slugify import slugify


class T(unittest.TestCase):
    def test_basic(self):
        self.assertEqual(slugify("Hello World"), "hello-world")
        self.assertEqual(slugify("  Already--slug  "), "already-slug")

    def test_accents_and_symbols(self):
        self.assertEqual(slugify("Crème brûlée & Café!"), "creme-brulee-cafe")
        self.assertEqual(slugify("Über 100% *wow*"), "uber-100-wow")

    def test_empty(self):
        self.assertEqual(slugify("!!!"), "")
        self.assertEqual(slugify(""), "")
