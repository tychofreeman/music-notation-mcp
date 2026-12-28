"""MCP server for musetool. All the work happens in core.py.

Runs over stdio:  python -m musetool.server
"""
import os
from functools import wraps
from importlib.resources import files
from pathlib import Path
from typing import Annotated, Any

from mcp.server.mcpserver import Image, MCPServer
from mcp.server.mcpserver.exceptions import ToolError
from mcp_types import ToolAnnotations
from pydantic import Field

from . import core

MAX_PAGES = 4  # preview images returned by one call

server = MCPServer(
    "musetool",
    instructions=(
        "Creates MuseScore files from a JSON score description. Call score_format before "
        "writing your first score. create_score validates the whole score, reports every "
        "problem at once, and returns a picture of the result: look at it before saying the "
        "score is done. Once the user has edited a score in MuseScore, that file is the "
        "master copy, so never set overwrite unless the user asked for it to be replaced."
    ),
)

ScorePath = Annotated[str, Field(description=(
    "File path. A bare name such as 'waltz.mscz' goes in the user's MuseScore scores folder."))]
Score = Annotated[dict[str, Any], Field(description="Score description; see score_format.")]
Overwrite = Annotated[bool, Field(description=(
    "Replace an existing file. Only when the user asked for that."))]


def _tool(**hints):
    """Register a tool whose ScoreErrors reach the model as readable text."""
    def register(fn):
        @wraps(fn)
        def call(*args, **kwargs):
            try:
                return fn(*args, **kwargs)
            except core.ScoreError as e:
                raise ToolError("\n".join(e.problems)) from e
        return server.tool(annotations=ToolAnnotations(open_world_hint=False, **hints),
                           structured_output=False)(call)
    return register


def _path(text):
    p = Path(text).expanduser()
    if p.is_absolute():
        return p
    folder = Path(os.environ.get("MUSETOOL_DIR") or core.SCORE_DIR).expanduser()
    folder.mkdir(parents=True, exist_ok=True)
    return folder / p


def _pages(path, first=1):
    pages = core.preview(path)
    if not 1 <= first <= len(pages):
        raise core.ScoreError(f"there is no page {first}; the score has {len(pages)}")
    shown = pages[first - 1:first - 1 + MAX_PAGES]
    last = first + len(shown) - 1
    return [f"Showing pages {first} to {last} of {len(pages)}.",
            *(Image(data=p, format="png") for p in shown)]


@_tool(read_only_hint=True)
def score_format() -> str:
    """How to write a score description: fields, note syntax, and an example.
    Read this before writing a score."""
    return files("musetool").joinpath("format.md").read_text(encoding="utf-8")


@_tool(read_only_hint=True)
def check_score(score: Score) -> str:
    """Validate a score description without writing anything. Lists every problem."""
    v = core.validate(score)
    return f"OK: {len(v['staves'])} staves, {len(v['expected'])} measures"


@_tool(destructive_hint=True)
def create_score(score: Score, path: ScorePath, overwrite: Overwrite = False) -> list:
    """Create a new .mscz score (or .musicxml) and return pictures of its pages.
    Refuses to replace an existing file unless overwrite is true."""
    out = core.create(score, _path(path), overwrite)
    try:
        return [f"Created {out}", *_pages(out)]
    except core.ScoreError as e:  # the score itself is fine
        return [f"Created {out}", f"No preview: {e}"]


@_tool(read_only_hint=True)
def view_score(path: ScorePath, first_page: int = 1) -> list:
    """Show pictures of an existing score's pages, up to 4 at a time."""
    return _pages(_path(path), first_page)


@_tool(destructive_hint=True)
def export_score(path: ScorePath, output: ScorePath, overwrite: Overwrite = False) -> str:
    """Export a score. The output's extension picks the format: .pdf, .png, .svg,
    .mid, .mp3, .wav, .musicxml or .mscz. PNG and SVG make one file per page."""
    made = core.convert(_path(path), _path(output), overwrite)
    return "Exported " + ", ".join(map(str, made))


def main():
    server.run("stdio")


if __name__ == "__main__":
    main()
