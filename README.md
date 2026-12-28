# musetool

Creates MuseScore scores from a small JSON description, so Claude can write a
score that you then open and edit in MuseScore. It works as an MCP server and as
a command line tool, both on the same core library.

Tested with MuseScore 3.2.3. MuseScore 4 is untested.

## Setup

You need Python 3.10 or later, and MuseScore. In this folder:

    pip install .

If MuseScore isn't found automatically, set the `MUSESCORE` environment variable
to its executable. If versions 3 and 4 are both installed, musetool uses 3.

## Connect Claude

Claude Code:

    claude mcp add --scope user musetool -- python -m musetool.server

Claude Desktop: run `musetool mcp-config`, and copy the `musetool` entry it
prints into `claude_desktop_config.json` (Settings, Developer, Edit Config).
Then quit Claude Desktop completely and open it again.

Then ask for a score, such as "write a 16-bar waltz for cello and piano".

| Tool | What it does |
|---|---|
| `score_format` | explains the score format to Claude |
| `check_score` | lists every problem in a description, without writing a file |
| `create_score` | writes a `.mscz` and returns pictures of its pages |
| `view_score` | shows the pages of an existing score |
| `export_score` | exports PDF, PNG, MIDI, MusicXML or audio |

A plain file name goes in `Documents/MuseScore3/Scores`. Set `MUSETOOL_DIR` to
use another folder.

## Command line

    musetool check  examples/evening-study.json
    musetool create examples/evening-study.json -o study.mscz
    musetool render study.mscz -o study.pdf

Use `-` to read JSON from stdin.

No command or tool replaces an existing file unless told to, with `--force` or
`overwrite`, so your edits in MuseScore are safe.

## Score format

See [format.md](src/musetool/format.md).

## Tests

    pip install -e ".[test]"
    pytest

Tests that need MuseScore are skipped when it isn't installed.
