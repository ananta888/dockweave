#!/usr/bin/env python3
"""Fetch one plugin from the pinned Klotzkette German legal skills release.

Usage:
  fetch_plugin.py --list [SEARCH]
  fetch_plugin.py <plugin-name> --out <dir> [--tag v500.00.0] [--force]

The plugin name is validated against references/plugins.json next to this
script. The downloaded ZIP is checked before extraction: only regular files
and directories are allowed, no absolute paths or parent traversal, and the
archive/unpacked size is bounded.
"""
import argparse
import json
import os
import shutil
import sys
import tempfile
import urllib.request
import zipfile
from pathlib import Path

DEFAULT_TAG = "v500.00.0"
REPO = "Klotzkette/claude-fuer-deutsches-recht"
MAX_BYTES = 256 * 1024 * 1024
MAX_FILES = 10000


def catalog_path():
    return Path(__file__).resolve().parent.parent / "references" / "plugins.json"


def load_catalog():
    with catalog_path().open(encoding="utf-8") as fh:
        data = json.load(fh)
    return {p["name"]: p for p in data if isinstance(p, dict) and p.get("name")}


def fail(message):
    print("error: " + message, file=sys.stderr)
    return 1


def checked_members(zf):
    total = 0
    files = 0
    members = []
    for info in zf.infolist():
        name = info.filename.replace("\\", "/")
        if name.startswith("/") or name.startswith("../") or "/../" in name or name == "..":
            raise ValueError("unsafe archive path: " + info.filename)
        # Symlinks or special entries are rejected.
        mode = (info.external_attr >> 16) & 0xFFFF
        if mode & 0o170000 and not (mode & 0o170000) in (0o100000, 0o040000):
            raise ValueError("unsupported archive entry type: " + info.filename)
        if info.is_dir():
            continue
        files += 1
        total += info.file_size
        if files > MAX_FILES or total > MAX_BYTES:
            raise ValueError("plugin archive too large")
        members.append(info)
    return members


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("plugin", nargs="?")
    ap.add_argument("--list", nargs="?", const="", metavar="SEARCH")
    ap.add_argument("--out", help="target directory")
    ap.add_argument("--tag", default=DEFAULT_TAG, help="release tag (default: %(default)s)")
    ap.add_argument("--force", action="store_true", help="replace an existing non-empty target")
    args = ap.parse_args(argv)

    catalog = load_catalog()
    if args.list is not None:
        needle = args.list.lower()
        for name in sorted(catalog):
            p = catalog[name]
            if needle and needle not in name.lower() and needle not in (p.get("description") or "").lower():
                continue
            print(f"{name}\t{p.get('source','')}\t{p.get('description','')}")
        return 0

    if not args.plugin or not args.out:
        ap.error("plugin and --out are required (or use --list)")
    if args.plugin not in catalog:
        return fail(f"unknown plugin {args.plugin!r}; use --list to see allowed plugins")

    out = Path(args.out).expanduser().resolve()
    if out.exists() and any(out.iterdir()) and not args.force:
        return fail(f"target {out} is not empty (use --force to replace)")
    out.parent.mkdir(parents=True, exist_ok=True)

    url = f"https://github.com/{REPO}/releases/download/{args.tag}/{args.plugin}.zip"
    req = urllib.request.Request(url, headers={"User-Agent": "dockweave-codecompass-legal-skill/1.0"})
    tmp_zip = None
    tmp_dir = None
    try:
        with tempfile.NamedTemporaryFile(prefix="cc-plugin-", suffix=".zip", delete=False) as tf:
            tmp_zip = Path(tf.name)
        with urllib.request.urlopen(req, timeout=60) as resp, tmp_zip.open("wb") as dst:
            if resp.status != 200:
                return fail(f"download failed: HTTP {resp.status}")
            total = 0
            while True:
                chunk = resp.read(65536)
                if not chunk:
                    break
                total += len(chunk)
                if total > MAX_BYTES:
                    return fail("plugin archive exceeds size limit")
                dst.write(chunk)
        with zipfile.ZipFile(tmp_zip) as zf:
            members = checked_members(zf)
            if not members:
                return fail("plugin archive is empty")
            tmp_dir = Path(tempfile.mkdtemp(prefix="cc-plugin-", dir=str(out.parent)))
            for info in members:
                dest = tmp_dir / info.filename.replace("\\", "/")
                if tmp_dir not in dest.resolve().parents and dest.resolve() != tmp_dir:
                    return fail("unsafe archive path: " + info.filename)
                dest.parent.mkdir(parents=True, exist_ok=True)
                with zf.open(info) as src, dest.open("wb") as dst:
                    shutil.copyfileobj(src, dst)
        if not (tmp_dir / ".claude-plugin" / "plugin.json").is_file():
            return fail("downloaded archive is not a plugin ZIP (.claude-plugin/plugin.json missing)")
        if out.exists():
            shutil.rmtree(out)
        os.replace(tmp_dir, out)
        tmp_dir = None
        print(f"installed {args.plugin} ({args.tag}) -> {out} ({len(members)} files)")
        return 0
    except Exception as exc:
        return fail(str(exc))
    finally:
        if tmp_zip and tmp_zip.exists():
            tmp_zip.unlink()
        if tmp_dir and tmp_dir.exists():
            shutil.rmtree(tmp_dir, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
