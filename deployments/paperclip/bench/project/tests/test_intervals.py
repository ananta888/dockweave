import unittest
from tasks.intervals import merge


class T(unittest.TestCase):
    def test_merge(self):
        self.assertEqual(merge([[1, 3], [2, 6], [8, 10], [15, 18]]), [[1, 6], [8, 10], [15, 18]])
        self.assertEqual(merge([[1, 2], [2, 3]]), [[1, 3]])
        self.assertEqual(merge([[5, 7], [1, 2], [3, 4]]), [[1, 2], [3, 4], [5, 7]])
        self.assertEqual(merge([[1, 10], [2, 3], [4, 5]]), [[1, 10]])
        self.assertEqual(merge([]), [])

    def test_input_unchanged(self):
        data = [[3, 4], [1, 2]]
        merge(data)
        self.assertEqual(data, [[3, 4], [1, 2]])
