# musetool

Creates MuseScore scores from a small JSON description, so Claude can write a
score that you then open and edit in MuseScore. Claude can also change notes,
chord symbols, tempos and line breaks in a score you already have, or add and
remove measures, keeping the rest of the file as it is. It works as an MCP server and as a command line tool, both on the
same core library.

Tested with MuseScore 3.2.3 and 3.6.2. MuseScore 4 is untested.

## Setup

You need [Go](https://go.dev/dl/) 1.25 or later to build it, and MuseScore to run
it. In this folder:

    go build ./cmd/musetool

That makes one file, `musetool` (`musetool.exe` on Windows), which needs nothing
else installed except MuseScore. Put it anywhere on your PATH.

If MuseScore isn't found automatically, set the `MUSESCORE` environment variable
to its executable. If versions 3 and 4 are both installed, musetool uses 3.

## Connect Claude

Claude Code:

    claude mcp add --scope user musetool -- musetool mcp

Claude Desktop: run `musetool mcp-config`, and copy the `musetool` entry it
prints into `claude_desktop_config.json` (Settings, Developer, Edit Config).
Then quit Claude Desktop completely and open it again.

Then ask for a score, such as "write a 16-bar waltz for cello and piano".

| Tool | What it does |
|---|---|
| `score_format` | explains the score format to Claude |
| `check_score` | lists every problem in a description, without writing a file |
| `create_score` | writes a `.mscz` and returns pictures of its pages |
| `read_score` | lists a score's parts, or gives the notes of one part as text |
| `edit_score` | changes measures, chord symbols, tempos or line breaks, and keeps everything else |
| `add_measures` | adds empty measures to every part |
| `remove_measures` | removes measures from every part |
| `view_score` | shows the pages of an existing score |
| `export_score` | exports PDF, PNG, MIDI, MusicXML or audio |

A plain file name goes in `Documents/MuseScore3/Scores`. Set `MUSETOOL_DIR` to
use another folder.

## Command line

    musetool check  examples/evening-study.json
    musetool create examples/evening-study.json -o study.mscz
    musetool render study.mscz -o study.pdf
    musetool read   study.mscz
    musetool read   study.mscz --part Cello --measures 5-8 > cello.json
    musetool edit   study.mscz cello.json -o study-2.mscz
    musetool add-measures    study.mscz --after 8 --count 4 -o study-3.mscz
    musetool remove-measures study.mscz --measures 5-8 -o study-4.mscz

Use `-` to read JSON from stdin.

No command or tool replaces an existing file unless told to, with `--force` or
`overwrite`, so your edits in MuseScore are safe.

## Score format

See [format.md](core/format.md). It covers standard notation, chord symbols,
tablature, drum sets and figured bass, and `examples` has a score for each. It also explains
editing.

## Code

- `core` does all the work: `notation.go` reads a measure, `validate.go` checks a
  score, `plan.go` and `musicxml.go` write it, and `musescore.go` runs MuseScore.
  `tab.go`, `drums.go`, `figures.go` and `tuplet.go` cover the rest.
- To edit, `mscx.go` opens the file, `staff.go` and `spans.go` read a staff,
  `write.go` turns it into text, and `edit.go` checks the new text and has
  MuseScore write those measures. `merge.go` puts them into the file.
  `measures.go` adds and removes measures. `chords.go` reads and changes chord
  symbols, and `marks.go` tempos and line breaks.
- `copies.go` finds the other places that show the same staff, which are linked
  tablature and separate parts, and `links.go` keeps MuseScore's links between
  them right.
- `server` (MCP) and `cmd/musetool` (command line) are thin layers over it.

The instrument table comes from music21; see
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## Tests

    go test ./...

Tests that need MuseScore are skipped when it isn't installed.

## Working on the code with Claude

Claude reads and changes the Go code through
[go-refactor-mcp](https://github.com/tychofreeman/go-refactor-mcp).
`CLAUDE.md` asks for it, `.mcp.json` starts the server, and hooks in
`.claude/settings.json` refuse direct reads and edits of `.go` files. The
scripts in `tools/gorefactor` install what's missing the first time. That can
take a few minutes, so if the server doesn't connect at first, reconnect it
with `/mcp`. The scripts need Bash, so on Windows use WSL.

Cloud threads in a claude.ai project
[load `CLAUDE.md` but not a repository's hooks or MCP servers](https://code.claude.com/docs/en/claude-projects#what-threads-pick-up-from-your-repositories).
There, Claude runs the same tools as commands, and the hooks come from a plugin
on your claude.ai account. To add it, open
[Customize > Plugins](https://claude.ai/customize/plugins), add
`tychofreeman/music-notation-mcp` as a marketplace, and turn on
`gorefactor-guards`. It does nothing outside cloud threads that have this
repository.
