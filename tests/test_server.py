"""Talks to the real server over stdio, the way Claude does."""
import asyncio
import json
import os
import sys
from pathlib import Path

import pytest
from mcp import Client, StdioServerParameters, stdio_client

from musetool import cli, core

EXAMPLE = json.loads((Path(__file__).parent.parent / "examples" / "evening-study.json").read_text())
try:
    core.find_musescore()
    HAVE_MUSESCORE = True
except core.ScoreError:
    HAVE_MUSESCORE = False
needs_musescore = pytest.mark.skipif(not HAVE_MUSESCORE, reason="MuseScore not installed")


def session(tmp_path, *calls):
    """Run calls in one server process; None lists the tools."""
    async def go():
        params = StdioServerParameters(command=sys.executable, args=["-m", "musetool.server"],
                                       env={**os.environ, "MUSETOOL_DIR": str(tmp_path)})
        async with Client(stdio_client(params)) as c:
            return [await (c.list_tools() if call is None else c.call_tool(*call)) for call in calls]
    return asyncio.run(go())


def text(result):
    return "\n".join(c.text for c in result.content if c.type == "text")


def test_tools_and_format(tmp_path):
    tools, fmt = session(tmp_path, None, ("score_format", {}))
    assert {t.name for t in tools.tools} == {
        "score_format", "check_score", "create_score", "view_score", "export_score"}
    assert "pitch:duration" in text(fmt)


def test_every_problem_reaches_the_model(tmp_path):
    bad = {"parts": [{"name": "Cello", "measures": ["C3:q", "H3:w", "C3:w C3:q"]}]}
    for tool, extra in (("check_score", {}), ("create_score", {"path": "bad.mscz"})):
        [r] = session(tmp_path, (tool, {"score": bad, **extra}))
        assert r.is_error
        assert all(f"measure {n}" in text(r) for n in (1, 2, 3))
    assert not list(tmp_path.iterdir())


@needs_musescore
def test_create_view_export(tmp_path):
    made, again, view, pdf, pdf_again, missing = session(
        tmp_path,
        ("create_score", {"score": EXAMPLE, "path": "study.mscz"}),
        ("create_score", {"score": EXAMPLE, "path": "study.mscz"}),
        ("view_score", {"path": "study.mscz"}),
        ("export_score", {"path": "study.mscz", "output": "study.pdf"}),
        ("export_score", {"path": "study.mscz", "output": "study.pdf"}),
        ("view_score", {"path": "nope.mscz"}))
    for r in (made, view):
        assert not r.is_error
        assert any(c.type == "image" for c in r.content)
    assert again.is_error and "already exists" in text(again)
    assert not pdf.is_error and (tmp_path / "study.pdf").read_bytes()[:4] == b"%PDF"
    assert pdf_again.is_error and "already exists" in text(pdf_again)
    assert missing.is_error and "no such file" in text(missing)


@needs_musescore
def test_overwrite_only_when_asked(tmp_path):
    mine = tmp_path / "mine.mscz"
    mine.write_bytes(b"edited by hand")
    [r] = session(tmp_path, ("create_score", {"score": EXAMPLE, "path": str(mine)}))
    assert r.is_error and mine.read_bytes() == b"edited by hand"
    [r] = session(tmp_path, ("create_score", {"score": EXAMPLE, "path": str(mine), "overwrite": True}))
    assert not r.is_error and mine.read_bytes()[:2] == b"PK"


def test_config_points_at_this_python(capsys):
    assert cli.main(["mcp-config"]) == 0
    entry = json.loads(capsys.readouterr().out)["mcpServers"]["musetool"]
    assert entry == {"command": sys.executable, "args": ["-m", "musetool.server"]}
