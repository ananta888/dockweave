import unittest
from tasks.csvline import parse_line


class T(unittest.TestCase):
    def test_fields(self):
        self.assertEqual(parse_line('a,b,c'), ["a", "b", "c"])
        self.assertEqual(parse_line('a,"b,c","d""e"'), ["a", "b,c", 'd"e'])
        self.assertEqual(parse_line(',x,'), ["", "x", ""])
        self.assertEqual(parse_line(''), [""])
        self.assertEqual(parse_line('"",""'), ["", ""])

    def test_unterminated(self):
        with self.assertRaises(ValueError):
            parse_line('a,"b')
