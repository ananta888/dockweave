#!/usr/bin/env python3
"""Small local RAG example for DockWeave agents (Python standard library only).

The script does retrieval; the calling agent performs the generation step:

  1. python3 rag.py index --root <dir> --store /memory/rag/index.json
  2. python3 rag.py context --store /memory/rag/index.json --query "..." > context.md
  3. Answer using only the retrieved context and cite [n] sources.

Backends:
  * embedded (default): local JSON file store; BM25 offline and optional
    hybrid/vector retrieval with an embeddings endpoint.
  * qdrant: optional HTTP REST vector store (dense vectors; requires an
    embeddings endpoint). Point to a local/private Qdrant via --qdrant-url or
    DOCKWEAVE_RAG_QDRANT_URL, collection via --collection or
    DOCKWEAVE_RAG_QDRANT_COLLECTION (optional DOCKWEAVE_RAG_QDRANT_API_KEY).

Optional embeddings use an OpenAI-compatible /embeddings endpoint, but only
when explicitly configured (--embeddings-url + --embeddings-model or
DOCKWEAVE_RAG_EMBEDDINGS_URL / DOCKWEAVE_RAG_EMBEDDINGS_MODEL). No data leaves
the machine unless that endpoint (or Qdrant) is configured by the operator.
"""
import argparse
import datetime as dt
import json
import math
import os
import re
import sys
import tempfile
import urllib.error
import urllib.request
from collections import Counter
from pathlib import Path

FORMAT = "dockweave-rag-example-v1"
DEFAULT_CHUNK_CHARS = 1200
DEFAULT_OVERLAP = 200
MAX_FILE_BYTES = 2 * 1024 * 1024
MAX_FILES = 5000
SKIP_DIRS = {".git", "node_modules", "__pycache__", ".venv", "venv", ".cache"}
ALLOWED_SUFFIXES = {
    ".md", ".markdown", ".txt", ".rst", ".json", ".jsonl", ".yaml", ".yml",
    ".toml", ".csv", ".tsv", ".py", ".go", ".js", ".ts", ".tsx", ".jsx",
    ".sh", ".html", ".css", ".sql", ".xml", ".ini", ".cfg",
}
SKIP_FILE_NAMES = {".env", ".env.local", ".DS_Store"}
SKIP_SUFFIXES = {".pem", ".key", ".p12", ".pfx", ".crt"}
TOKEN_RE = re.compile(r"[^\W_]+", re.UNICODE)
STOPWORDS = {
    "der", "die", "das", "den", "dem", "des", "ein", "eine", "einer", "eines",
    "einem", "einen", "und", "oder", "aber", "in", "im", "ist", "sind", "war",
    "mit", "von", "zu", "zur", "zum", "für", "auf", "als", "am", "an", "bei",
    "nicht", "auch", "sich", "dass", "noch", "nur", "nach", "über", "unter",
    "vor", "aus", "wenn", "dann", "wer", "wie", "was", "wo", "wann", "warum",
    "the", "and", "for", "with", "from", "this", "that", "are", "is", "of",
    "to", "in", "on", "or", "be", "as", "by", "it", "at", "a", "an",
}


class RagError(Exception):
    pass


def tokenize(text):
    return [t for t in (m.group(0).lower() for m in TOKEN_RE.finditer(text or "")) if len(t) > 1 and t not in STOPWORDS]


def is_skipped_file(name):
    return name.startswith(".") or name in SKIP_FILE_NAMES or any(name.endswith(s) for s in SKIP_SUFFIXES)


def collect_files(roots):
    files = []
    seen = set()
    for raw_root in roots:
        root = Path(raw_root).expanduser().resolve()
        if not root.exists():
            raise RagError(f"root does not exist: {raw_root}")
        candidates = [root] if root.is_file() else []
        if root.is_dir():
            for dirpath, dirnames, filenames in os.walk(root):
                dirnames[:] = sorted(d for d in dirnames if d not in SKIP_DIRS and not d.startswith("."))
                for fn in sorted(filenames):
                    candidates.append(Path(dirpath) / fn)
        for path in candidates:
            if path.is_symlink() or not path.is_file():
                continue
            if path.suffix.lower() not in ALLOWED_SUFFIXES or is_skipped_file(path.name):
                continue
            try:
                if path.stat().st_size > MAX_FILE_BYTES:
                    continue
                real = str(path.resolve())
            except OSError:
                continue
            if real in seen:
                continue
            data = path.read_bytes()
            if b"\x00" in data[:4096]:
                continue
            seen.add(real)
            try:
                text = data.decode("utf-8")
            except UnicodeDecodeError:
                text = data.decode("utf-8", errors="replace")
            files.append((path.resolve(), text))
            if len(files) > MAX_FILES:
                raise RagError(f"too many files (limit {MAX_FILES}); narrow the roots")
    return files


def split_long_line(line, limit):
    return [line[i:i + limit] for i in range(0, len(line), limit)] or [""]


def chunk_document(path, text, max_chars, overlap):
    lines = text.splitlines()
    chunks = []
    heading = ""
    buf, start_line, last_line = [], 0, 0

    def emit():
        nonlocal buf, start_line, heading
        if not buf:
            return
        body = "\n".join(buf).strip()
        if body:
            chunks.append({
                "path": str(path),
                "start_line": start_line,
                "end_line": last_line,
                "heading": heading,
                "text": body,
            })
        # overlap: keep trailing lines up to overlap characters
        kept = []
        size = 0
        for line in reversed(buf):
            if kept and size + len(line) + 1 > overlap:
                break
            if len(line) + 1 > overlap and kept:
                break
            kept.append(line)
            size += len(line) + 1
        kept.reverse()
        buf = kept
        start_line = last_line - len(kept) + 1 if kept else last_line + 1

    for lineno, line in enumerate(lines, 1):
        if line.lstrip().startswith("#"):
            heading = line.strip()
        pieces = [line] if len(line) <= max_chars else split_long_line(line, max_chars)
        for piece in pieces:
            candidate = sum(len(x) + 1 for x in buf) + len(piece) + 1
            if buf and candidate > max_chars:
                emit()
            if not buf:
                start_line = lineno
            buf.append(piece)
            last_line = lineno
    emit()
    return chunks


def embeddings_endpoint(url):
    u = url.rstrip("/")
    return u if u.endswith("/embeddings") else u + "/embeddings"


def embed_texts(url, model, texts, api_key=None):
    if not url or not model:
        raise RagError("embeddings require both URL and model")
    out = []
    endpoint = embeddings_endpoint(url)
    for i in range(0, len(texts), 32):
        batch = texts[i:i + 32]
        body = json.dumps({"model": model, "input": batch}).encode("utf-8")
        headers = {"Content-Type": "application/json", "User-Agent": "dockweave-rag-example/1.0"}
        if api_key:
            headers["Authorization"] = "Bearer " + api_key
        req = urllib.request.Request(endpoint, data=body, headers=headers, method="POST")
        try:
            with urllib.request.urlopen(req, timeout=60) as resp:
                raw = resp.read(32 * 1024 * 1024)
        except urllib.error.HTTPError as exc:
            detail = exc.read(300).decode("utf-8", "replace")
            raise RagError(f"embeddings request failed: HTTP {exc.code}: {detail}") from None
        except Exception as exc:
            raise RagError(f"embeddings request failed: {exc}") from None
        try:
            payload = json.loads(raw.decode("utf-8"))
            data = sorted(payload["data"], key=lambda x: x.get("index", 0))
            vectors = [list(map(float, item["embedding"])) for item in data]
        except Exception as exc:
            raise RagError(f"invalid embeddings response: {exc}") from None
        if len(vectors) != len(batch):
            raise RagError("embeddings response count mismatch")
        out.extend(vectors)
    return out


def write_json_atomic(path, payload):
    target = Path(path).expanduser().resolve()
    target.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp = tempfile.mkstemp(prefix=".rag-", dir=str(target.parent))
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            json.dump(payload, fh, ensure_ascii=False, indent=1)
            fh.write("\n")
        os.replace(tmp, target)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)


def load_index(path):
    p = Path(path).expanduser()
    try:
        with p.open(encoding="utf-8") as fh:
            data = json.load(fh)
    except FileNotFoundError:
        raise RagError(f"index not found: {path} (run index first)") from None
    except Exception as exc:
        raise RagError(f"cannot read index {path}: {exc}") from None
    if data.get("format") != FORMAT or not isinstance(data.get("chunks"), list):
        raise RagError(f"unsupported index format in {path}")
    return data


def qdrant_config(args):
    url = (getattr(args, "qdrant_url", "") or os.environ.get("DOCKWEAVE_RAG_QDRANT_URL", "")).rstrip("/")
    if not url:
        raise RagError("--qdrant-url or DOCKWEAVE_RAG_QDRANT_URL is required for --backend qdrant")
    collection = getattr(args, "collection", "") or os.environ.get("DOCKWEAVE_RAG_QDRANT_COLLECTION", "dockweave_rag")
    if not re.fullmatch(r"[A-Za-z0-9_.-]{1,120}", collection):
        raise RagError(f"invalid qdrant collection name: {collection!r}")
    key = os.environ.get("DOCKWEAVE_RAG_QDRANT_API_KEY", "")
    return url, collection, key


def qdrant_http(base, method, path, body=None, api_key=None):
    """Perform one Qdrant REST call. Returns (status, parsed_json_or_{})."""
    data = json.dumps(body).encode("utf-8") if body is not None else None
    headers = {"User-Agent": "dockweave-rag-example/1.0"}
    if data is not None:
        headers["Content-Type"] = "application/json"
    if api_key:
        headers["api-key"] = api_key
    req = urllib.request.Request(base + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            raw = resp.read(64 * 1024 * 1024)
            status = resp.status
    except urllib.error.HTTPError as exc:
        raw = exc.read(2048)
        status = exc.code
    except Exception as exc:
        raise RagError(f"qdrant request failed: {exc}") from None
    if not raw:
        return status, {}
    try:
        return status, json.loads(raw.decode("utf-8"))
    except Exception:
        if status >= 300:
            return status, {"raw": raw.decode("utf-8", "replace")[:500]}
        raise RagError("qdrant returned invalid JSON") from None


def qdrant_index(args, files, chunks, vectors, model):
    qurl, collection, key = qdrant_config(args)
    dim = len(vectors[0]) if vectors else 0
    if args.recreate:
        st, data = qdrant_http(qurl, "DELETE", f"/collections/{collection}", api_key=key)
        if st not in (200, 404):
            raise RagError(f"qdrant delete collection failed: HTTP {st} {str(data)[:200]}")
    st, data = qdrant_http(qurl, "GET", f"/collections/{collection}", api_key=key)
    if st == 404:
        st, data = qdrant_http(qurl, "PUT", f"/collections/{collection}",
                               {"vectors": {"size": dim, "distance": "Cosine"}}, api_key=key)
        if st not in (200, 201):
            raise RagError(f"qdrant create collection failed: HTTP {st} {str(data)[:200]}")
    elif st == 200:
        try:
            size = ((data.get("result") or {}).get("config") or {}).get("params", {}).get("vectors", {}).get("size")
        except Exception:
            size = None
        if isinstance(size, int) and size != dim:
            raise RagError(f"qdrant collection {collection!r} has vector size {size}, expected {dim}; use --recreate")
    else:
        raise RagError(f"qdrant collection check failed: HTTP {st} {str(data)[:200]}")
    points = []
    for i, (chunk, vec) in enumerate(zip(chunks, vectors), 1):
        payload = {k: chunk.get(k, "") for k in ("path", "start_line", "end_line", "heading", "text")}
        points.append({"id": i, "vector": vec, "payload": payload})
    for start in range(0, len(points), 64):
        st, data = qdrant_http(qurl, "PUT", f"/collections/{collection}/points?wait=true",
                               {"points": points[start:start + 64]}, api_key=key)
        if st not in (200, 201):
            raise RagError(f"qdrant upsert failed: HTTP {st} {str(data)[:200]}")
    print(f"indexed {len(files)} files -> {len(points)} chunks (qdrant {qurl} collection={collection})")
    print(f"embeddings: {model} dim={dim}")
    return 0


def cmd_index(args):
    if args.chunk_chars < 100 or args.overlap < 0 or args.overlap >= args.chunk_chars:
        raise RagError("require chunk_chars >= 100 and 0 <= overlap < chunk_chars")
    backend = args.backend
    url = args.embeddings_url or os.environ.get("DOCKWEAVE_RAG_EMBEDDINGS_URL", "")
    model = args.embeddings_model or os.environ.get("DOCKWEAVE_RAG_EMBEDDINGS_MODEL", "")
    if backend == "embedded":
        if not args.store:
            raise RagError("--store is required for --backend embedded")
        if args.recreate:
            raise RagError("--recreate is only supported with --backend qdrant")
        if bool(url) != bool(model):
            raise RagError("set both embeddings URL and model (or neither)")
    else:
        if not url or not model:
            raise RagError("--backend qdrant requires --embeddings-url and --embeddings-model (dense vectors)")
    files = collect_files(args.root)
    chunks = []
    for path, text in files:
        chunks.extend(chunk_document(path, text, args.chunk_chars, args.overlap))
    if not chunks:
        raise RagError("no indexable text files found")
    vectors = None
    if url and model:
        vectors = embed_texts(url, model, [c["text"] for c in chunks],
                              os.environ.get("DOCKWEAVE_RAG_EMBEDDINGS_API_KEY"))
    if backend == "qdrant":
        return qdrant_index(args, files, chunks, vectors, model)
    if vectors:
        for chunk, vec in zip(chunks, vectors):
            chunk["embedding"] = vec
        emb = {"model": model, "dim": len(vectors[0]) if vectors else 0}
    else:
        emb = None
    for idx, chunk in enumerate(chunks, 1):
        chunk["id"] = idx
    payload = {
        "format": FORMAT,
        "created_at": dt.datetime.now(dt.timezone.utc).isoformat(),
        "chunk_chars": args.chunk_chars,
        "overlap": args.overlap,
        "roots": [str(Path(r).expanduser().resolve()) for r in args.root],
        "file_count": len(files),
        "chunk_count": len(chunks),
        "embeddings": emb,
        "chunks": chunks,
    }
    write_json_atomic(args.store, payload)
    print(f"indexed {len(files)} files -> {len(chunks)} chunks ({args.store})")
    if emb:
        print(f"embeddings: {emb['model']} dim={emb['dim']}")
    return 0


def bm25_scores(index, query_tokens):
    chunks = index["chunks"]
    docs = [tokenize(c.get("text", "")) for c in chunks]
    n = len(docs)
    if n == 0 or not query_tokens:
        return [0.0] * n
    df = Counter()
    for tokens in docs:
        df.update(set(tokens))
    avgdl = sum(len(d) for d in docs) / n or 1.0
    k1, b = 1.5, 0.75
    qcount = Counter(query_tokens)
    scores = []
    for tokens in docs:
        tf = Counter(tokens)
        dl = len(tokens) or 1
        score = 0.0
        for term, qn in qcount.items():
            freq = tf.get(term)
            if not freq:
                continue
            idf = math.log(1.0 + (n - df[term] + 0.5) / (df[term] + 0.5))
            score += qn * idf * (freq * (k1 + 1.0)) / (freq + k1 * (1.0 - b + b * dl / avgdl))
        scores.append(score)
    return scores


def cosine(a, b):
    if not a or not b or len(a) != len(b):
        return 0.0
    dot = sum(x * y for x, y in zip(a, b))
    na = math.sqrt(sum(x * x for x in a))
    nb = math.sqrt(sum(y * y for y in b))
    return dot / (na * nb) if na and nb else 0.0


def search_index(index, query, top, mode, url="", model="", api_key=None):
    q = tokenize(query)
    if not q:
        return [], "none"
    bm = bm25_scores(index, q)
    has_vec = bool(index.get("embeddings")) and all("embedding" in c for c in index["chunks"])
    if mode == "auto":
        mode = "hybrid" if has_vec and url else "lexical"
    if mode in ("hybrid", "vector"):
        if not has_vec:
            raise RagError("index has no embeddings; re-index with --embeddings-url and --embeddings-model")
        if not url:
            raise RagError("--embeddings-url (or DOCKWEAVE_RAG_EMBEDDINGS_URL) is required for vector/hybrid search")
        model = model or (index.get("embeddings") or {}).get("model", "")
        qvec = embed_texts(url, model, [query], api_key)[0]
        vec = [cosine(qvec, c["embedding"]) for c in index["chunks"]]
    else:
        vec = [0.0] * len(index["chunks"])
    max_bm = max(bm) if bm else 0.0
    results = []
    for i, chunk in enumerate(index["chunks"]):
        lscore = bm[i]
        vscore = vec[i]
        if mode == "lexical":
            combined = lscore
        elif mode == "vector":
            combined = vscore
        else:
            nb = lscore / max_bm if max_bm > 0 else 0.0
            combined = 0.55 * vscore + 0.45 * nb
        if mode == "lexical" and lscore <= 0:
            continue
        if mode == "vector" and vscore <= 0:
            continue
        results.append({
            "score": round(combined, 6),
            "lexical_score": round(lscore, 6),
            "vector_score": round(vscore, 6),
            "path": chunk.get("path", ""),
            "start_line": chunk.get("start_line", 0),
            "end_line": chunk.get("end_line", 0),
            "heading": chunk.get("heading", ""),
            "text": chunk.get("text", ""),
        })
    if mode != "vector":
        results.sort(key=lambda r: (r["score"], r["lexical_score"]), reverse=True)
    else:
        results.sort(key=lambda r: r["score"], reverse=True)
    return results[:max(1, top)], mode


def qdrant_search(args, query, top):
    qurl, collection, key = qdrant_config(args)
    emb_url = args.embeddings_url or os.environ.get("DOCKWEAVE_RAG_EMBEDDINGS_URL", "")
    emb_model = args.embeddings_model or os.environ.get("DOCKWEAVE_RAG_EMBEDDINGS_MODEL", "")
    if not emb_url or not emb_model:
        raise RagError("qdrant search requires --embeddings-url and --embeddings-model (or DOCKWEAVE_RAG_EMBEDDINGS_*)")
    qvec = embed_texts(emb_url, emb_model, [query], os.environ.get("DOCKWEAVE_RAG_EMBEDDINGS_API_KEY"))[0]
    body = {"vector": qvec, "limit": max(1, top), "with_payload": True, "with_vector": False}
    st, data = qdrant_http(qurl, "POST", f"/collections/{collection}/points/search", body, api_key=key)
    items = None
    if st == 200:
        items = data.get("result")
    elif st == 404:
        # Newer Qdrant query API fallback.
        st, data = qdrant_http(qurl, "POST", f"/collections/{collection}/points/query",
                               {"query": qvec, "limit": max(1, top), "with_payload": True}, api_key=key)
        if st == 200:
            res = data.get("result")
            items = res.get("points") if isinstance(res, dict) else res
    if st != 200 or not isinstance(items, list):
        raise RagError(f"qdrant search failed: HTTP {st} {str(data)[:200]}")
    results = []
    for item in items:
        payload = item.get("payload") or {}
        score = float(item.get("score", 0.0))
        results.append({
            "score": round(score, 6),
            "lexical_score": 0.0,
            "vector_score": round(score, 6),
            "path": payload.get("path", ""),
            "start_line": payload.get("start_line", 0),
            "end_line": payload.get("end_line", 0),
            "heading": payload.get("heading", ""),
            "text": payload.get("text", ""),
        })
    return results, "vector(qdrant)"


def retrieve(args, query, top):
    if args.backend == "qdrant":
        if args.mode == "lexical":
            raise RagError("lexical mode requires --backend embedded; qdrant uses dense vectors")
        return qdrant_search(args, query, top)
    if not args.store:
        raise RagError("--store is required for --backend embedded")
    index = load_index(args.store)
    url = args.embeddings_url or os.environ.get("DOCKWEAVE_RAG_EMBEDDINGS_URL", "")
    model = args.embeddings_model or os.environ.get("DOCKWEAVE_RAG_EMBEDDINGS_MODEL", "")
    return search_index(index, query, top, args.mode, url, model,
                        os.environ.get("DOCKWEAVE_RAG_EMBEDDINGS_API_KEY"))


def cmd_search(args):
    results, mode = retrieve(args, args.query, args.top)
    if args.json:
        print(json.dumps({"query": args.query, "mode": mode, "results": results}, ensure_ascii=False, indent=1))
        return 0
    print(f"query: {args.query}\nmode: {mode}\n")
    if not results:
        print("no hits")
        return 0
    for i, r in enumerate(results, 1):
        print(f"[{i}] {r['path']}:{r['start_line']}-{r['end_line']} score={r['score']} {r['heading']}")
        print("    " + r["text"].replace("\n", " ")[:240])
    return 0


def cmd_context(args):
    results, mode = retrieve(args, args.query, args.top)
    print("# RAG context (rag-example)")
    print(f"query: {args.query}")
    print(f"retrieval: {mode}")
    print("Cite sources as [n] with path and line range. If the context is insufficient, say so.\n")
    if not results:
        print("No matching chunks found.")
        return 0
    used = 0
    for i, r in enumerate(results, 1):
        header = f"[{i}] {r['path']}:{r['start_line']}-{r['end_line']}"
        if r.get("heading"):
            header += f" — {r['heading']}"
        block = header + "\n" + r["text"]
        remaining = args.max_chars - used
        if remaining <= 0:
            break
        if len(block) > remaining:
            block = block[:max(0, remaining - 24)].rstrip() + "\n...[truncated]"
        print(block)
        print()
        used += len(block) + 1
    return 0


def cmd_stats(args):
    if args.backend == "qdrant":
        qurl, collection, key = qdrant_config(args)
        st, data = qdrant_http(qurl, "GET", f"/collections/{collection}", api_key=key)
        if st != 200:
            raise RagError(f"qdrant collection stats failed: HTTP {st} {str(data)[:200]}")
        result = data.get("result") or {}
        print(json.dumps({
            "backend": "qdrant",
            "collection": collection,
            "points_count": result.get("points_count"),
            "vectors_count": result.get("vectors_count"),
            "config": result.get("config"),
        }, ensure_ascii=False, indent=1))
        return 0
    if not args.store:
        raise RagError("--store is required for --backend embedded")
    index = load_index(args.store)
    print(json.dumps({
        "backend": "embedded",
        "format": index.get("format"),
        "created_at": index.get("created_at"),
        "roots": index.get("roots"),
        "file_count": index.get("file_count"),
        "chunk_count": index.get("chunk_count"),
        "chunk_chars": index.get("chunk_chars"),
        "overlap": index.get("overlap"),
        "embeddings": index.get("embeddings"),
    }, ensure_ascii=False, indent=1))
    return 0


def add_backend_args(p):
    p.add_argument("--backend", choices=["embedded", "qdrant"], default="embedded",
                   help="embedded JSON store (default) or optional Qdrant HTTP vector store")
    p.add_argument("--qdrant-url", default="", help="Qdrant base URL, e.g. http://127.0.0.1:6333")
    p.add_argument("--collection", default="", help="Qdrant collection name (default: DOCKWEAVE_RAG_QDRANT_COLLECTION or dockweave_rag)")


def build_parser():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest="cmd", required=True)

    idx = sub.add_parser("index", help="index files into a local JSON store or Qdrant")
    idx.add_argument("--root", action="append", required=True, help="file or directory to index (repeatable)")
    idx.add_argument("--store", help="embedded index-JSON file, e.g. /memory/rag/index.json")
    idx.add_argument("--chunk-chars", type=int, default=DEFAULT_CHUNK_CHARS)
    idx.add_argument("--overlap", type=int, default=DEFAULT_OVERLAP)
    idx.add_argument("--embeddings-url", default="", help="OpenAI-compatible base URL, e.g. http://host/v1")
    idx.add_argument("--embeddings-model", default="")
    idx.add_argument("--recreate", action="store_true", help="qdrant only: delete and recreate the collection (destructive)")
    add_backend_args(idx)
    idx.set_defaults(func=cmd_index)

    for name, fn in (("search", cmd_search), ("context", cmd_context)):
        p = sub.add_parser(name)
        p.add_argument("--store", help="embedded index-JSON file")
        p.add_argument("--query", required=True)
        p.add_argument("--top", type=int, default=5)
        p.add_argument("--mode", choices=["auto", "lexical", "hybrid", "vector"], default="auto")
        p.add_argument("--embeddings-url", default="")
        p.add_argument("--embeddings-model", default="")
        add_backend_args(p)
        if name == "search":
            p.add_argument("--json", action="store_true")
        else:
            p.add_argument("--max-chars", type=int, default=6000)
        p.set_defaults(func=fn)

    st = sub.add_parser("stats", help="show index metadata")
    st.add_argument("--store", help="embedded index-JSON file")
    add_backend_args(st)
    st.set_defaults(func=cmd_stats)
    return ap


def main(argv=None):
    args = build_parser().parse_args(argv)
    try:
        return args.func(args)
    except RagError as exc:
        print(f"rag-example error: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
