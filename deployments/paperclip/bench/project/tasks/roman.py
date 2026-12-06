"""Roman numerals.

to_roman(n): 1..3999 -> canonical numeral (subtractive form, e.g. 4 -> "IV");
ValueError outside that range.
from_roman(s): canonical numeral -> int; ValueError for anything that is not
the canonical form of a number in 1..3999 (e.g. "IIII", "IC", "", "abc").
"""


def to_roman(n: int) -> str:
    raise NotImplementedError


def from_roman(s: str) -> int:
    raise NotImplementedError
