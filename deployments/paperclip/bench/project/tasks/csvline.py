"""parse_line(line) -> list of str

One CSV line, comma separated. A field in double quotes may contain commas
and doubled quotes ("" -> "). Unquoted fields are taken as they are. An empty
line is one empty field. ValueError for an unterminated quote.
"""


def parse_line(line: str) -> list:
    raise NotImplementedError
