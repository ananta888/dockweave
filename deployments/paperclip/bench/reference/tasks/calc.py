import re

_TOK = re.compile(r"\s*(?:(\d+(?:\.\d+)?)|(.))")


def evaluate(expr):
    toks = []
    for num, op in _TOK.findall(expr):
        if num:
            toks.append(("n", float(num)))
        elif op.strip():
            if op not in "+-*/()":
                raise ValueError(op)
            toks.append(("o", op))
    pos = 0

    def peek():
        return toks[pos] if pos < len(toks) else (None, None)

    def take():
        nonlocal pos
        pos += 1
        return toks[pos - 1]

    def expr_():
        v = term()
        while peek() in (("o", "+"), ("o", "-")):
            op = take()[1]
            r = term()
            v = v + r if op == "+" else v - r
        return v

    def term():
        v = unary()
        while peek() in (("o", "*"), ("o", "/")):
            op = take()[1]
            r = unary()
            if op == "/" and r == 0:
                raise ValueError("division by zero")
            v = v * r if op == "*" else v / r
        return v

    def unary():
        if peek() == ("o", "-"):
            take()
            return -unary()
        return atom()

    def atom():
        k, v = peek()
        if k == "n":
            take()
            return v
        if (k, v) == ("o", "("):
            take()
            r = expr_()
            if peek() != ("o", ")"):
                raise ValueError("missing )")
            take()
            return r
        raise ValueError("unexpected token")

    if not toks:
        raise ValueError("empty")
    out = expr_()
    if pos != len(toks):
        raise ValueError("trailing input")
    return out
