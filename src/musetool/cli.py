"""Command line for musetool. All the work happens in core.py."""
import argparse
import json
import sys
from pathlib import Path

from . import core


def _read(path):
    try:
        text = sys.stdin.read() if path == "-" else Path(path).read_text(encoding="utf-8")
        return json.loads(text)
    except OSError as e:
        raise core.ScoreError(f"can't read {path}: {e.strerror}")
    except json.JSONDecodeError as e:
        raise core.ScoreError(f"{path} isn't valid JSON: {e}")


def main(argv=None):
    ap = argparse.ArgumentParser(prog="musetool", description="Create MuseScore scores from JSON.")
    sub = ap.add_subparsers(dest="cmd", required=True)
    c = sub.add_parser("check", help="validate a description")
    c.add_argument("spec", help="JSON file, or - for stdin")
    c = sub.add_parser("create", help="build a score")
    c.add_argument("spec", help="JSON file, or - for stdin")
    c.add_argument("-o", "--out", required=True, help=".mscz or .musicxml")
    c.add_argument("--force", action="store_true", help="replace an existing file")
    c = sub.add_parser("render", help="export a score (pdf, png, mid, musicxml...)")
    c.add_argument("score")
    c.add_argument("-o", "--out", required=True)
    c.add_argument("--force", action="store_true", help="replace an existing file")
    sub.add_parser("mcp-config", help="print the settings that connect Claude to musetool")
    a = ap.parse_args(argv)
    try:
        if a.cmd == "check":
            v = core.validate(_read(a.spec))
            print(f"OK: {len(v['staves'])} staves, {len(v['expected'])} measures")
        elif a.cmd == "create":
            print(core.create(_read(a.spec), a.out, a.force))
        elif a.cmd == "render":
            print(*core.convert(a.score, a.out, a.force), sep="\n")
        else:
            entry = {"command": sys.executable, "args": ["-m", "musetool.server"]}
            print(json.dumps({"mcpServers": {"musetool": entry}}, indent=2))
    except core.ScoreError as e:
        print("\n".join(f"error: {p}" for p in e.problems), file=sys.stderr)
        return 1
    return 0
