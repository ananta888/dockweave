"""LRUCache(capacity)

get(key, default=None): value or default; a hit makes the key most recently used.
put(key, value): insert or update (also makes it most recently used); when the
cache is over capacity, the least recently used key is evicted.
len(cache): number of keys. capacity < 1 raises ValueError.
"""


class LRUCache:
    def __init__(self, capacity: int):
        raise NotImplementedError
