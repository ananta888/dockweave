"""parse_duration(text) -> int seconds

Units d, h, m, s, in this order, each at most once, e.g. "1h30m", "2d", "45s",
"1d2h3m4s". Whitespace around the text is ignored. ValueError for an empty
string, unknown units, a wrong order, repeated units or missing numbers.
"""


def parse_duration(text: str) -> int:
    raise NotImplementedError
