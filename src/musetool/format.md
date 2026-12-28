# Score format


A score is one JSON object. A full example is at the end.

- Top level: `title`, `composer`, `key` ("G major"), `time` ("3/4"), `tempo`,
  `tempo_text`, `pickup` (length in quarter notes), `parts`, `changes`, `endings`.
- Part: `name`, `instrument` (defaults to the name), and either `clef` +
  `measures`, or `staves` (a list of `clef` + `measures`) for piano.
- Clefs: `treble`, `bass`, `alto`, `tenor`, `treble8vb`.
- `changes`: entries with `measure` plus any of `key`, `time`, `tempo`,
  `tempo_text`, `rehearsal`, `repeat_start`, `repeat_end`, `barline`.
- `endings`: first and second endings, such as
  `[{"number": 1, "from": 7, "to": 8}, {"number": 2, "from": 9}]`. `to` defaults
  to `from`, and `number` can be a list such as `[1, 2]`. Every ending but the
  last gets its end-repeat sign for you. Put `repeat_start` in `changes`, unless
  the repeat goes back to the beginning.
- `measure` counts from 1 and includes the pickup, so with a pickup it is one
  higher than the number MuseScore prints.
- Write notes at sounding pitch. Parts for transposing instruments such as
  clarinet are transposed for you.

## Notes

Each measure is a string of `pitch:duration` tokens.

| Write | Meaning |
|---|---|
| `C4:q` `F#3:e` `Bb2:h` | note (C4 is middle C; `##` and `bb` work) |
| `[C3 G3]:h` | chord |
| `r:q` | rest |
| `R` | whole-measure rest |
| `w h q e s t` | whole, half, quarter, eighth, 16th, 32nd |
| `q.` `q..` | dotted, double dotted |
| `e/3` | triplet eighth |
| `C4:h~` | tied to the next note |
| `(C4:q D4:q)` | slur; may cross barlines |
| `C4:q{up,mf}` | markings |
| `C5:h D5:h \| C4:w` | two voices, upper voice first (up to four) |
| `D5:e{grace} C5:q` | grace note with a slash, before C5 |
| `D5:s{appog} E5:s{appog} C5:q` | grace notes without a slash |
| `C4:q{clef=tenor}` | clef change just before this note |
| `C4:q{p,<} D4:q E4:h{f}` | crescendo from p to f |
| `C4:q{>} D4:q E4:h{!}` | diminuendo through the end of E4 |

Accidentals are always explicit: in G major, write `F#3`, not `F3`.

Markings: `stacc ten acc marc up down ferm`, dynamics `ppp` to `fff` plus
`sf sfz fp`, and `finger=2`, `lyric=la`, `text=pizz.` (values can't contain
commas or `}`).

Each voice must fill the measure by itself. A voice can appear in some measures
and not others, but a tie, slur or hairpin can't continue into a measure where
its voice is missing. Clef changes go in the first voice.

A hairpin (`<` or `>`) ends just before the next dynamic or hairpin in its
voice, or with the note marked `!`. For a hairpin on one note, write `C4:w{<,!}`.

Grace notes take no time, so they don't count towards the measure's beats. They
accept only articulations and fingerings. To slur one to its main note, write
`(D5:e{grace} C5:q)`.

Not supported yet: tuplets other than triplets, and grace notes after a note.

## Example

```json
{
  "title": "Second Study",
  "composer": "musetool example",
  "key": "D major",
  "time": "4/4",
  "tempo": 96,
  "tempo_text": "Moderato",
  "changes": [{"measure": 2, "repeat_start": true}],
  "endings": [
    {"number": 1, "from": 4, "to": 5},
    {"number": 2, "from": 6}
  ],
  "parts": [
    {
      "name": "Cello",
      "instrument": "Violoncello",
      "clef": "bass",
      "measures": [
        "D3:q{p,<} F#3:q A3:q D4:q",
        "(C#4:e{grace} D4:h{f}) A3:q{>} F#3:q{!}",
        "(A3:q{clef=tenor,mp,<} D4:q F#4:q A4:q)",
        "B4:h{f,>} (G4:s{appog} F#4:s{appog} E4:h)",
        "D4:q{p} C#4:q B3:h{clef=bass}",
        "[D3 A3]:w{pp,<,!}"
      ]
    },
    {
      "name": "Piano",
      "staves": [
        {
          "clef": "treble",
          "measures": [
            "R",
            "F#5:h E5:h | A4:q D5:q C#5:q A4:q",
            "D5:h.~ D5:q | F4:q F#4:q G4:h",
            "D5:w | R",
            "G5:q{f,<} F#5:q E5:h{!} | B4:h C#5:h~",
            "D5:w | C#5:h D5:h"
          ]
        },
        {
          "clef": "bass",
          "measures": [
            "R",
            "D3:w",
            "B2:h r:q F#4:q{clef=treble}",
            "G4:w",
            "r:h{clef=bass} G3:h | E3:h A2:h",
            "D3:w"
          ]
        }
      ]
    }
  ]
}
```
