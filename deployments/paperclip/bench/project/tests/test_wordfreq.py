import unittest
from tasks.wordfreq import top_words


class T(unittest.TestCase):
    def test_counts(self):
        text = "The cat and the hat. The CAT's hat! And a bat."
        self.assertEqual(top_words(text, 3), [("the", 3), ("and", 2), ("hat", 2)])
        self.assertEqual(top_words("b a b a c", 2), [("a", 2), ("b", 2)])

    def test_edge(self):
        self.assertEqual(top_words("", 3), [])
        self.assertEqual(top_words("x y", 0), [])
        self.assertEqual(top_words("Don't don't", 5), [("don't", 2)])
