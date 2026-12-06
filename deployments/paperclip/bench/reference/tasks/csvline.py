def parse_line(line):
    out, cur, i, n = [], "", 0, len(line)
    while True:
        if i < n and line[i] == '"':
            i += 1
            while True:
                if i >= n:
                    raise ValueError("unterminated quote")
                if line[i] == '"':
                    if i + 1 < n and line[i + 1] == '"':
                        cur += '"'
                        i += 2
                        continue
                    i += 1
                    break
                cur += line[i]
                i += 1
        while i < n and line[i] != ",":
            cur += line[i]
            i += 1
        out.append(cur)
        cur = ""
        if i >= n:
            return out
        i += 1
