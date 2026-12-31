# Score format

A score is one JSON object. A full example is at the end.

- Top level: `title`, `composer`, `key` ("G major"), `time` ("3/4"), `tempo`,
  `tempo_text`, `pickup` (length in quarter notes), `parts`, `changes`, `endings`.
- Part: `name`, `instrument` (defaults to the name), and either `clef` +
  `measures`, or `staves` (a list of `clef` + `measures`) for piano. For
  tablature add `tab`, for chord symbols `chords`, and for drums see below.
- Clefs: `treble`, `bass`, `alto`, `tenor`, `treble8vb` and `bass8vb` (both
  sound an octave lower than they look, as guitar and bass guitar do).
- `changes`: entries with `measure` plus any of `key`, `time`, `tempo`,
  `tempo_text`, `rehearsal`, `repeat_start`, `repeat_end`, `barline`,
  `line_break`. With `"line_break": true` a new line of music starts after that
  measure. `tempo` counts quarter notes a minute.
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
| `e/5` `s/6` `s/7:8` | other tuplets; see below |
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

Other markings: `stacc ten acc marc up down ferm`, dynamics `ppp` to `fff` plus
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

## Tuplets

Put `/` and the number of notes after the duration of every note in the tuplet:
`C4:e/5 D4:e/5 E4:e/5 F4:e/5 G4:e/5` is five eighths in the time of four.
`q/3 e/3` works too, and rests can take part.

From 2 to 15 notes take the usual time: 3 in the time of 2, 5 6 7 in the time of
4, 9 to 15 in the time of 8, and for dotted beats as in 6/8, 2 and 4 in the time
of 3, 8 in the time of 6. For another time, write it after a colon: `e/5:3` is
five eighths in the time of three.

Brackets are made as short as the notes allow: `q/3 e/3 e/3 q/3` gives two. To
choose, name the note value being counted: `q/3:2q e/3:2q e/3:2q q/3:2q` is one
bracket, three quarters in the time of two. A tuplet can't cross a barline or
hold another tuplet.

## Chord symbols

Chord symbols such as Am7 go above a staff. Beside `measures`, add `chords` with
one string for each measure:

```json
{"name": "Cello", "measures": ["G2:w", "A2:h D3:h", "G2:w"], "chords": ["G", "Am7:h D7:h", ""]}
```

- Each symbol stands at its own time, whatever the notes do. A duration such as
  `:h` says how long until the next one. The last symbol in a measure can go
  without, so `G` is enough for a whole measure, and `Am7:h D7` for two halves.
- `r:q` stands for a time without a new symbol: `r:q D7` puts D7 on beat 2.
- Write a root, then the kind of chord: `G`, `Am`, `D7`, `Bbmaj7`, `G#dim7`,
  `F#m7b5`, `A7b9`, `Dsus4`, `C6/9`. `G/B` adds a bass note, and `N.C.` means no
  chord.
- Write them at sounding pitch, like notes. They are transposed with the part.
- For a piano, put `chords` in the staff that they go above.

They are only names: they add no notes to the staff.

## Tablature

Add `tab` to a part for guitar, bass, ukulele, banjo, mandolin or similar:

- `"tab": "linked"` gives a standard staff with tablature below it. In a `.mscz`,
  changing a note in one changes the other.
- `"tab": "only"` gives tablature alone. It doesn't print rests.

Write notes as usual, at sounding pitch. Strings and frets are chosen for you,
as low on the neck as possible. To choose, add `string=` with 1 for the highest
string: `B4:q{string=2}`, or for a chord one string per note in the same order,
`[E3 B3]:q{string=5 4}`.

These instruments have a usual tuning. For others, or another tuning, list the
open strings with the lowest line first:
`"tuning": ["D2", "A2", "D3", "G3", "B3", "E4"]`.

## Drums

Give the part the instrument `Drums`, and no `clef`. Write drum names instead of
pitches: `[snare hihat]:e`. Put hands in the first voice (stems up) and feet in
the second (stems down): `hihat:q [snare hihat]:q | kick:h`.

`kick snare stick hihat openhat pedalhat ride bell crash splash china tom1 tom2
floor cowbell tambourine clap`

`stick` is a side stick, `bell` is the bell of the ride cymbal, and `tom1` is the
higher tom.

## Figured bass

Add `fig=` to a bass note, with figures from top to bottom: `D3:q{fig=6 5}`. A
figure is a number from 1 to 9 with an optional `#`, `b` or `n` (natural) before
it, or one of those alone for the third. `6+` is a raised 6, and `5/` a
diminished 5. To change figures while the note lasts, put `-` between them:
`G2:h{fig=6 4-5 3}` divides the note equally.

Not supported yet: tuplets inside tuplets, and grace notes after a note.

## Editing an existing score

`read_score` (`musetool read`) gives measures of a part in the notation above,
and `edit_score` (`musetool edit`) replaces them:

```json
{"part": "Sax", "first_measure": 5, "measures": ["C3:q E3:q D3:q G3:q", null, "D3:w"]}
```

- Notes are at sounding pitch, also for a saxophone or clarinet. Reading and
  editing both say how the printed pitch differs.
- `null` leaves a measure as it is. Reading gives `null`, and the reason under
  `not_shown`, for a measure that this notation can't write.
- A measure's new text replaces everything the notation can express, including
  dynamics and lyrics, so keep what should stay. What it can't express, such as
  rehearsal marks, stays where it was. So do chord symbols. Something attached to a
  note, such as a tremolo, goes only if that note goes.
- A tie, slur or hairpin can run into measures outside the edit only if those
  fit. If they don't, edit both measures together.
- For a piano, add `"staff": 1` or `2`.
- For tablature with a standard staff, edit the standard staff, and the
  tablature follows. For tablature alone, edit that. Reading adds `string=` only
  where a note isn't on the string that would be chosen for it. Keep it, or the
  note moves to that string.
- Separate parts (File > Parts in MuseScore) follow every edit, and stay linked
  to the score.

To change chord symbols, give `chords` in the same form as in a description, with
or without `measures`. The first entry is for `first_measure`. `""` removes the
symbols of a measure, and `null` leaves them:

```json
{"part": "Sax", "first_measure": 5, "chords": ["Am7:h D7", null, ""]}
```

To change tempos and line breaks, give `changes`. They are for the whole score,
so they need no part:

```json
{"changes": [{"measure": 1, "tempo": 72, "tempo_text": "Andante"}, {"measure": 8, "line_break": true}]}
```

- Only `tempo`, `tempo_text` and `line_break` can change here. What an entry
  leaves out stays. `"tempo": 0` removes the number, `"tempo_text": ""` the words,
  and `"line_break": false` the break.
- `read_score` without a part lists the tempos and line breaks there are.
- Separate parts get the tempo too, but have line breaks of their own.

`add_measures` (`musetool add-measures`) puts empty measures into every part,
after a given measure or, for 0, at the start. They have the time and key in
force there. Then `edit_score` can fill them. `remove_measures` (`musetool
remove-measures`) takes measures out of every part. The key, time, clef and tempo
they set stay in force. Slurs, hairpins and endings grow and shrink with the
score. A tie that no longer reaches its note goes, and so does a slur that loses
one of its ends. Both tools say what went.

Not supported yet: parts that change instrument midway.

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
