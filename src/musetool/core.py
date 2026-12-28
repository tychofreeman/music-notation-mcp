"""Core library: turn a JSON score description into a MuseScore file.

The CLI (cli.py) and the MCP server (server.py) are thin layers over this
module. The description format is documented in format.md.
"""
from __future__ import annotations

import io
import os
import re
import shutil
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
from fractions import Fraction
from pathlib import Path

from PIL import Image
from music21 import (
    articulations, bar, chord, clef, dynamics, expressions, instrument, key,
    layout, metadata, meter, note, spanner, stream, tempo, tie,
)


class ScoreError(Exception):
    """The score description is wrong. Holds every problem found."""

    def __init__(self, problems):
        self.problems = [problems] if isinstance(problems, str) else list(problems)
        super().__init__("\n".join(self.problems))


# ------------------------------------------------------------ note syntax

DURATIONS = {
    "w": Fraction(4), "h": Fraction(2), "q": Fraction(1), "e": Fraction(1, 2),
    "s": Fraction(1, 4), "t": Fraction(1, 8),
}
ARTICULATIONS = {
    "stacc": articulations.Staccato, "ten": articulations.Tenuto,
    "acc": articulations.Accent, "marc": articulations.StrongAccent,
    "up": articulations.UpBow, "down": articulations.DownBow,
}
DYNAMICS = {"ppp", "pp", "p", "mp", "mf", "f", "ff", "fff", "sf", "sfz", "fp"}
CLEFS = {
    "treble": clef.TrebleClef, "bass": clef.BassClef, "alto": clef.AltoClef,
    "tenor": clef.TenorClef, "treble8vb": clef.Treble8vbClef,
}
HAIRPINS = {"<": dynamics.Crescendo, ">": dynamics.Diminuendo}
PITCH = re.compile(r"([A-G])(##|bb|#|b)?(\d)")
TOKEN = re.compile(
    r"(?P<open>\()?"
    r"(?P<what>\[[^\]]*\]|r|[A-G](?:##|bb|#|b)?\d)"
    r":(?P<dur>[whqest])(?P<dots>\.{0,2})(?P<trip>/3)?"
    r"(?P<tie>~)?"
    r"(?:\{(?P<attrs>[^}]*)\})?"
    r"(?P<close>\))?(?=\s|$)"
)
MAX_VOICES = 4
KEY = re.compile(r"([A-G][#b]?) (major|minor)")
TIME = re.compile(r"(\d+)/(1|2|4|8|16|32)")


def _pitch(text):
    m = PITCH.fullmatch(text)
    if not m:
        raise ScoreError(f"bad pitch {text!r} (expected something like C4, F#3, Bb2)")
    return m[1] + (m[2] or "").replace("b", "-") + m[3]


def parse_measure(text):
    """Turn 'C5:h D5:h | C4:w' into one list of events per voice. A voice that
    rests for the whole measure is None."""
    voices = text.split("|")
    if len(voices) > MAX_VOICES:
        raise ScoreError(f"has {len(voices)} voices; a staff can have at most {MAX_VOICES}")
    out, problems = [], []
    for i, v in enumerate(voices, 1):
        prefix = f"voice {i}: " if len(voices) > 1 else ""
        if v.strip() == "R" or (not v.strip() and len(voices) == 1):
            out.append(None)
            continue
        try:
            if not v.strip():
                raise ScoreError("is empty (write R for a whole-measure rest)")
            events = _parse_voice(v)
            if i > 1 and any(e["clef"] for e in events):
                raise ScoreError("put clef changes in the first voice")
            out.append(events)
        except ScoreError as e:
            problems += [prefix + p for p in e.problems]
    if problems:
        raise ScoreError(problems)
    return out


def _parse_voice(text):
    events, pos, text = [], 0, text.strip()
    while pos < len(text):
        m = TOKEN.match(text, pos)
        if not m:
            raise ScoreError(f"can't read {text[pos:].split()[0]!r}")
        what, base = m["what"], DURATIONS[m["dur"]]
        length = base * {0: 1, 1: Fraction(3, 2), 2: Fraction(7, 4)}[len(m["dots"])]
        if m["trip"]:
            length *= Fraction(2, 3)
        if what == "r":
            pitches = []
        elif what.startswith("["):
            pitches = [_pitch(p) for p in what[1:-1].split()]
            if not pitches:
                raise ScoreError("empty chord []")
        else:
            pitches = [_pitch(what)]
        if m["tie"] and not pitches:
            raise ScoreError("a rest can't be tied")
        if (m["open"] or m["close"]) and not pitches:
            raise ScoreError("a slur must start and end on a note, not a rest")

        ev = dict(pitches=pitches, length=length, tie=bool(m["tie"]),
                  open=bool(m["open"]), close=bool(m["close"]),
                  marks=[], dynamic=None, fermata=False, lyric=None, text=None,
                  finger=None, grace=None, clef=None, hairpin=None, hairpin_end=False)
        for a in filter(None, (x.strip() for x in (m["attrs"] or "").split(","))):
            name, _, value = a.partition("=")
            if a in ARTICULATIONS:
                ev["marks"].append(a)
            elif a in DYNAMICS:
                ev["dynamic"] = a
            elif a == "ferm":
                ev["fermata"] = True
            elif a in ("grace", "appog"):
                ev["grace"] = a
            elif a in HAIRPINS:
                ev["hairpin"] = a
            elif a == "!":
                ev["hairpin_end"] = True
            elif name == "clef":
                if value not in CLEFS:
                    raise ScoreError(f"unknown clef {value!r} (use {', '.join(CLEFS)})")
                ev["clef"] = value
            elif name in ("lyric", "text") and value:
                ev[name] = value
            elif name == "finger" and value.isdigit():
                ev["finger"] = int(value)
            else:
                raise ScoreError(f"unknown marking {a!r}")
        if not pitches and (ev["marks"] or ev["lyric"] or ev["finger"] is not None):
            raise ScoreError("a rest can't have articulations, fingerings or lyrics")
        if ev["grace"]:
            if not pitches:
                raise ScoreError("a rest can't be a grace note")
            if ev["tie"] or m["dots"] or m["trip"]:
                raise ScoreError("a grace note can't be tied, dotted or a triplet")
            if any(ev[k] for k in ("dynamic", "fermata", "lyric", "text", "clef",
                                   "hairpin", "hairpin_end")):
                raise ScoreError("a grace note takes only articulations and fingerings; "
                                 "put other markings on the note after it")
            ev["written"], ev["length"] = length, Fraction(0)
        elif events and events[-1]["grace"] and not pitches:
            raise ScoreError("a grace note must come before a note, not a rest")
        events.append(ev)
        pos = m.end()
        while pos < len(text) and text[pos].isspace():
            pos += 1
    if events[-1]["grace"]:
        raise ScoreError("a grace note must come before a note in the same measure")
    return events


# ------------------------------------------------------------- validation

def _bar_length(ts):
    n, d = ts.split("/")
    return Fraction(int(n) * 4, int(d))


def _beats(x):
    return str(x.numerator) if x.denominator == 1 else f"{float(x):.3f}".rstrip("0")


def _unknown(obj, allowed, where, problems):
    for k in obj:
        if k not in allowed:
            problems.append(f"{where}: unknown field {k!r} (allowed: {', '.join(sorted(allowed))})")


def _check_settings(obj, where, problems):
    if "key" in obj and not KEY.fullmatch(str(obj["key"])):
        problems.append(f"{where}: bad key {obj['key']!r} (expected e.g. 'G major', 'C# minor')")
    if "time" in obj and not TIME.fullmatch(str(obj["time"])):
        problems.append(f"{where}: bad time {obj['time']!r} (expected e.g. '4/4')")
    if "tempo" in obj and not (type(obj["tempo"]) in (int, float) and obj["tempo"] > 0):
        problems.append(f"{where}: tempo must be a positive number")


def _load_instrument(name):
    try:
        return instrument.fromString(name)
    except Exception:
        return None


def validate(spec):
    """Check a description and return a normalised form. Raises ScoreError
    listing every problem at once, so a caller can fix them in one pass."""
    problems = []
    if not isinstance(spec, dict):
        raise ScoreError("the score must be a JSON object")
    _unknown(spec, {"title", "composer", "key", "time", "tempo", "tempo_text",
                    "pickup", "parts", "changes", "endings"}, "score", problems)
    _check_settings(spec, "score", problems)
    if not isinstance(spec.get("parts"), list) or not spec["parts"]:
        raise ScoreError(problems + ["score: 'parts' must be a non-empty list"])

    pickup = None
    if spec.get("pickup") is not None:
        try:
            pickup = Fraction(str(spec["pickup"]))
            if pickup <= 0:
                raise ValueError
        except (ValueError, ZeroDivisionError):
            problems.append("score: pickup must be a positive number of quarter notes")

    # Flatten parts into staves.
    staves = []
    for i, p in enumerate(spec["parts"], 1):
        where = f"part {i}"
        if not isinstance(p, dict):
            problems.append(f"{where}: must be an object")
            continue
        where = f"part {i} ({p.get('name', 'unnamed')})"
        _unknown(p, {"name", "instrument", "clef", "measures", "staves"}, where, problems)
        inst = p.get("instrument") or p.get("name")
        if not isinstance(inst, str) or _load_instrument(inst) is None:
            problems.append(f"{where}: unknown instrument {inst!r}")
        if ("staves" in p) == ("measures" in p):
            problems.append(f"{where}: give either 'measures' or 'staves'")
            continue
        group = p.get("staves", [p])
        if not isinstance(group, list) or not group:
            problems.append(f"{where}: 'staves' must be a non-empty list")
            continue
        for j, s in enumerate(group, 1):
            w = where + (f", staff {j}" if "staves" in p else "")
            if not isinstance(s, dict) or not isinstance(s.get("measures"), list):
                problems.append(f"{w}: 'measures' must be a list of strings")
                continue
            if "staves" in p:
                _unknown(s, {"clef", "measures"}, w, problems)
            if s.get("clef", "treble") not in CLEFS:
                problems.append(f"{w}: unknown clef {s['clef']!r} (use {', '.join(CLEFS)})")
            staves.append(dict(where=w, part=i - 1, clef=s.get("clef"), raw=s["measures"]))

    counts = {s["where"]: len(s["raw"]) for s in staves}
    if len(set(counts.values())) > 1:
        problems.append("staves have different numbers of measures: " +
                        ", ".join(f"{k} has {v}" for k, v in counts.items()))
    n = max(counts.values(), default=0)
    if n == 0:
        raise ScoreError(problems + ["score: there are no measures"])

    changes = {}
    raw_changes = spec.get("changes", [])
    if not isinstance(raw_changes, list):
        problems.append("score: 'changes' must be a list")
        raw_changes = []
    for c in raw_changes:
        num = c.get("measure") if isinstance(c, dict) else None
        if type(num) is not int or not 1 <= num <= n:
            problems.append(f"changes: 'measure' must be between 1 and {n}: {c!r}")
            continue
        w = f"changes, measure {num}"
        _unknown(c, {"measure", "key", "time", "tempo", "tempo_text",
                     "rehearsal", "repeat_start", "repeat_end", "barline"}, w, problems)
        _check_settings(c, w, problems)
        if c.get("barline", "double") not in ("double", "final"):
            problems.append(f"{w}: barline must be 'double' or 'final'")
        if num in changes:
            problems.append(f"{w}: listed twice; merge into one entry")
        changes[num] = c

    # Expected length of every measure.
    ts, expected = spec.get("time", "4/4"), []
    for num in range(1, n + 1):
        ts = changes.get(num, {}).get("time", ts)
        good = TIME.fullmatch(str(ts))
        expected.append(pickup if num == 1 and pickup else (_bar_length(ts) if good else None))

    endings = _check_endings(spec.get("endings", []), n, changes, problems)

    for s in staves:
        s["measures"] = []
        states = {}  # voice number -> what is still open in that voice
        for num, raw in enumerate(s["raw"], 1):
            w = f"{s['where']}, measure {num}"
            if not isinstance(raw, str):
                problems.append(f"{w}: must be a string")
                voices = None
            else:
                try:
                    voices = parse_measure(raw)
                except ScoreError as e:
                    problems += [f"{w}: {p}" for p in e.problems]
                    voices = None
            s["measures"].append(voices or [])
            if voices is None:
                states = {}  # can't tell what was open, so don't report it as broken
                continue
            if num == 1 and voices[0] and voices[0][0]["clef"]:
                problems.append(f"{w}: set the opening clef with the staff's 'clef' field")
            for vi in range(1, max([len(voices), *states]) + 1):
                vw = f"{w}, voice {vi}" if len(voices) > 1 or vi > 1 else w
                state = states.setdefault(vi, dict(slur=None, tie=None, hairpin=None))
                if vi <= len(voices):
                    _check_voice(voices[vi - 1], expected[num - 1], num, vw, state, problems)
                    continue
                for what in ("slur", "tie", "hairpin"):
                    if state[what]:
                        problems.append(f"{vw}: the {what} from measure {_since(state[what])} "
                                        "continues into a measure without this voice")
                del states[vi]
        for vi, state in states.items():
            vw = s["where"] + (f", voice {vi}" if vi > 1 else "")
            if state["slur"]:
                problems.append(f"{vw}: slur opened in measure {state['slur']} is never closed")
            if state["tie"]:
                problems.append(f"{vw}: the last note has a tie leading nowhere")
            if state["hairpin"]:
                problems.append(f"{vw}: hairpin opened in measure {state['hairpin']} is never "
                                "closed (end it with a dynamic, or ! on its last note)")

    if problems:
        raise ScoreError(problems)
    return dict(spec=spec, staves=staves, changes=changes, expected=expected, pickup=pickup,
                endings=endings)


def _since(opened):
    return opened[1] if isinstance(opened, tuple) else opened


def _check_voice(events, want, num, w, state, problems):
    """Check one voice of one measure, updating what it leaves open."""
    if events is None:  # whole-measure rest
        if state["tie"]:
            problems.append(f"{w}: the tie from measure {state['tie'][1]} leads into a rest")
            state["tie"] = None
        return
    got = sum((e["length"] for e in events), Fraction(0))
    if want is not None and got != want:
        diff = "short" if got < want else "over"
        problems.append(f"{w}: has {_beats(got)} quarter-note beats, needs "
                        f"{_beats(want)} ({_beats(abs(want - got))} {diff})")
    run = Fraction(0)
    for e in events:
        if e["open"]:
            if state["slur"]:
                problems.append(f"{w}: slur opened inside the slur from measure {state['slur']}")
            state["slur"] = num
        if e["close"]:
            if not state["slur"]:
                problems.append(f"{w}: slur closed but never opened")
            state["slur"] = None
        if e["grace"]:
            continue
        trip = e["length"].denominator % 3 == 0
        run = run + e["length"] if trip else run
        if not trip and run.denominator % 3 == 0:
            problems.append(f"{w}: triplet group is incomplete")
            run = Fraction(0)
        if state["tie"] and not set(state["tie"][0]) & set(e["pitches"]):
            problems.append(f"{w}: the tie from measure {state['tie'][1]} doesn't reach the same pitch")
        state["tie"] = (e["pitches"], num) if e["tie"] else None
        # A dynamic or a new hairpin ends the open one just before this note;
        # "!" ends it with this note.
        ended = state["hairpin"] and (e["dynamic"] or e["hairpin"])
        if ended:
            state["hairpin"] = None
        if e["hairpin"]:
            state["hairpin"] = num
        if e["hairpin_end"]:
            if not state["hairpin"] and not ended:
                problems.append(f"{w}: hairpin closed but never opened")
            state["hairpin"] = None
    if run.denominator % 3 == 0:
        problems.append(f"{w}: triplet group is incomplete")


def _check_endings(raw, n, changes, problems):
    """Return endings as dicts of numbers, from, to and repeat, in score order."""
    if not isinstance(raw, list):
        problems.append("score: 'endings' must be a list")
        return []
    out = []
    for e in raw:
        if not isinstance(e, dict):
            problems.append(f"endings: must be objects: {e!r}")
            continue
        _unknown(e, {"number", "from", "to"}, "endings", problems)
        numbers = e.get("number") if isinstance(e.get("number"), list) else [e.get("number")]
        first, last = e.get("from"), e.get("to", e.get("from"))
        if not numbers or any(type(x) is not int or x < 1 for x in numbers):
            problems.append(f"endings: 'number' must be a positive number or a list of them: {e!r}")
        elif type(first) is not int or type(last) is not int or not 1 <= first <= last <= n:
            problems.append(f"endings: 'from' and 'to' must be measures between 1 and {n}: {e!r}")
        else:
            out.append(dict(numbers=numbers, first=first, last=last, repeat=False))
    out.sort(key=lambda e: e["first"])

    groups = []  # endings that directly follow each other, such as 1 then 2
    for e in out:
        before = groups[-1][-1] if groups else None
        if before and e["first"] <= before["last"]:
            problems.append(f"endings: two endings overlap at measure {e['first']}")
        if before and e["first"] == before["last"] + 1 and e["numbers"][0] != 1:
            groups[-1].append(e)
        else:
            groups.append([e])
    for g in groups:
        w = f"endings, measure {g[0]['first']}"
        used = [x for e in g for x in e["numbers"]]
        if used != list(range(1, len(used) + 1)):
            problems.append(f"{w}: endings side by side must be numbered 1, 2, ... in order; "
                            f"got {', '.join(map(str, used))}")
        if len(g) == 1:
            if not changes.get(g[0]["last"], {}).get("repeat_end"):
                problems.append(f"{w}: this ending needs a second one after it, or a "
                                f"repeat_end in measure {g[0]['last']}")
        for e in g[:-1]:
            e["repeat"] = True  # every ending but the last goes back
    return out


# --------------------------------------------------------------- building

def _key(text):
    tonic, mode = text.split()
    return key.Key(tonic.replace("b", "-"), mode)


def _make_note(ev, prev):
    if not ev["pitches"]:
        n = note.Rest()
    elif len(ev["pitches"]) == 1:
        n = note.Note(ev["pitches"][0])
    else:
        n = chord.Chord(ev["pitches"])
    n.quarterLength = ev.get("written", ev["length"])
    incoming = set(prev["pitches"]) if prev and prev["tie"] else set()
    members = n.notes if isinstance(n, chord.Chord) else [n]
    for one, name in zip(members, ev["pitches"]):
        came, goes = name in incoming, ev["tie"]
        if came or goes:
            one.tie = tie.Tie("continue" if came and goes else "stop" if came else "start")
    for m in ev["marks"]:
        n.articulations.append(ARTICULATIONS[m]())
    if ev["finger"] is not None:
        n.articulations.append(articulations.Fingering(ev["finger"]))
    if ev["fermata"]:
        f = expressions.Fermata()
        f.type = "upright"  # music21 defaults to inverted
        n.expressions.append(f)
    if ev["lyric"]:
        n.addLyric(ev["lyric"])
    if ev["grace"]:
        n = n.getGrace(appoggiatura=ev["grace"] == "appog")
        n.duration.slash = ev["grace"] == "grace"
    return n


class _VoiceBuilder:
    """Adds one voice of a staff to its measures, keeping track of the slurs,
    ties and hairpins that cross barlines."""

    def __init__(self, part):
        self.part = part
        self.prev = self.last = self.slur = self.hairpin = None
        self.before, self.before_length = None, None  # the previous measure

    def _end_hairpin(self, last):
        if self.hairpin:
            kind, first = self.hairpin
            self.part.insert(0, kind(first) if first is last else kind(first, last))
        self.hairpin = None

    def add(self, events, length, measure, target):
        """Notes go in target: the measure itself, or one voice inside it."""
        self._add(events, length, measure, target)
        self.before, self.before_length = measure, length

    def _add(self, events, length, measure, target):
        if events is None:
            r = note.Rest(quarterLength=length)
            r.fullMeasure = True
            target.insert(0, r)
            self.prev, self.last = None, r
            return
        at = Fraction(0)
        for ev in events:
            n = _make_note(ev, self.prev)
            if ev["clef"]:
                new = CLEFS[ev["clef"]]()
                if at:
                    measure.insert(at, new)
                else:  # by convention, printed before the barline
                    self.before.insert(self.before_length, new)
            if ev["dynamic"]:
                measure.insert(at, dynamics.Dynamic(ev["dynamic"]))
            if ev["text"]:
                t = expressions.TextExpression(ev["text"])
                t.placement = "above"
                measure.insert(at, t)
            target.insert(at, n)
            if ev["open"]:
                self.slur = n
            if ev["close"]:
                if self.slur is not n:
                    self.part.insert(0, spanner.Slur([self.slur, n]))
                self.slur = None
            if ev["grace"]:
                continue
            if ev["dynamic"] or ev["hairpin"]:
                self._end_hairpin(self.last)
            if ev["hairpin"]:
                self.hairpin = HAIRPINS[ev["hairpin"]], n
            if ev["hairpin_end"]:
                self._end_hairpin(n)
            at += ev["length"]
            self.prev, self.last = ev, n


def _tempo(settings):
    if "tempo" not in settings and "tempo_text" not in settings:
        return None
    if "tempo" not in settings:
        return tempo.TempoText(settings["tempo_text"])
    return tempo.MetronomeMark(settings.get("tempo_text"), settings["tempo"])


def build(spec):
    """Validate a description and return a music21 Score."""
    v = validate(spec)
    top = {"key": "C major", "time": "4/4", **spec}
    out = stream.Score()
    out.metadata = metadata.Metadata()
    out.metadata.title = spec.get("title", "Untitled")
    out.metadata.composer = spec.get("composer", "")

    goes_back = {e["last"] for e in v["endings"] if e["repeat"]}
    groups = {}
    for si, s in enumerate(v["staves"]):
        info = spec["parts"][s["part"]]
        grand = "staves" in info
        part = stream.PartStaff() if grand else stream.Part()
        part.id = f"P{s['part'] + 1}-{si + 1}"
        inst = _load_instrument(info.get("instrument") or info["name"])
        inst.partName = info.get("name") or inst.instrumentName
        part.partName = inst.partName
        part.insert(0, inst)
        part.atSoundingPitch = True
        # Notes are written as they sound; transposing instruments are
        # converted to written pitch on export.
        bar_len, builders = Fraction(4), {}
        for num, voices in enumerate(s["measures"], 1):
            offset_num = num - 1 if v["pickup"] else num
            m = stream.Measure(number=offset_num)
            settings = dict(v["changes"].get(num, {}))
            if num == 1:
                settings = {**top, **settings}
                if s["clef"]:
                    m.insert(0, CLEFS[s["clef"]]())
            if "key" in settings:
                m.insert(0, _key(settings["key"]))
            if "time" in settings:
                m.insert(0, meter.TimeSignature(settings["time"]))
                bar_len = _bar_length(settings["time"])
            if si == 0:
                mark = _tempo(settings)
                if mark:
                    m.insert(0, mark)
                if settings.get("rehearsal"):
                    m.insert(0, expressions.RehearsalMark(str(settings["rehearsal"])))
            want = v["expected"][num - 1]
            for vi, events in enumerate(voices, 1):
                if vi not in builders:
                    builders[vi] = _VoiceBuilder(part)
                target = m if len(voices) == 1 else stream.Voice(id=str(vi))
                builders[vi].add(events, want, m, target)
                if target is not m:
                    m.insert(0, target)
            if num == 1 and v["pickup"]:
                m.paddingLeft = bar_len - want
            if settings.get("repeat_start"):
                m.leftBarline = bar.Repeat(direction="start")
            if settings.get("repeat_end") or num in goes_back:
                m.rightBarline = bar.Repeat(direction="end")
            elif settings.get("barline"):
                m.rightBarline = bar.Barline(settings["barline"])
            elif num == len(s["measures"]):
                m.rightBarline = bar.Barline("final")
            part.append(m)
        for e in v["endings"] if si == 0 else ():  # one bracket, above the top staff
            part.insert(0, spanner.RepeatBracket(
                list(part.getElementsByClass(stream.Measure))[e["first"] - 1:e["last"]],
                number=e["numbers"]))
        out.insert(0, part)
        if grand:
            groups.setdefault(s["part"], []).append(part)
    for idx, members in groups.items():
        out.insert(0, layout.StaffGroup(members, name=spec["parts"][idx].get("name"),
                                        symbol="brace", barTogether=True))
    return out


def write_musicxml(score, path):
    score.write("musicxml", fp=str(path))
    tree = ET.parse(path)
    # music21 counts voices across the staves of a piano part, which makes
    # MuseScore put the lower staff in the wrong voice. Give each staff its
    # own block of four, as MuseScore does.
    for m in tree.iter("measure"):
        renumbered = {}
        for n in m.iter("note"):
            staff, voice = int(n.findtext("staff", "1")), n.find("voice")
            if voice is None:
                continue
            block = renumbered.setdefault(staff, {})
            block.setdefault(voice.text, len(block) + 1)
            voice.text = str((staff - 1) * MAX_VOICES + block[voice.text])
    with open(path, "wb") as f:
        f.write(b'<?xml version="1.0" encoding="UTF-8"?>\n'
                b'<!DOCTYPE score-partwise PUBLIC "-//Recordare//DTD MusicXML 4.0 Partwise//EN" '
                b'"http://www.musicxml.org/dtds/partwise.dtd">\n')
        tree.write(f, encoding="utf-8")


# -------------------------------------------------------------- MuseScore

SCORE_DIR = Path.home() / "Documents" / "MuseScore3" / "Scores"  # MuseScore 3's default


def find_musescore():
    """Path of the MuseScore program. Version 3 wins when 4 is also installed,
    because MuseScore 3 can't open files saved by 4."""
    if os.environ.get("MUSESCORE"):
        return os.environ["MUSESCORE"]
    for name in ("mscore3", "musescore3", "MuseScore3", "mscore", "musescore",
                 "mscore4portable", "MuseScore4"):
        if shutil.which(name):
            return shutil.which(name)
    for p in ("/Applications/MuseScore 3.app/Contents/MacOS/mscore",
              r"C:\Program Files\MuseScore 3\bin\MuseScore3.exe",
              r"C:\Program Files (x86)\MuseScore 3\bin\MuseScore3.exe",
              "/Applications/MuseScore 4.app/Contents/MacOS/mscore",
              r"C:\Program Files\MuseScore 4\bin\MuseScore4.exe"):
        if os.path.exists(p):
            return p
    raise ScoreError("MuseScore not found. Install it, or set the MUSESCORE "
                     "environment variable to its executable. You can still "
                     "write .musicxml without it.")


def _run_musescore(*args):
    env = dict(os.environ)
    if sys.platform.startswith("linux") and not (env.get("DISPLAY") or env.get("WAYLAND_DISPLAY")):
        env.setdefault("QT_QPA_PLATFORM", "offscreen")
    exe = find_musescore()
    try:
        # stdin is closed because the MCP server's own stdin carries the protocol.
        return subprocess.run([exe, *map(str, args)], stdin=subprocess.DEVNULL,
                              capture_output=True, text=True, errors="replace",
                              env=env, timeout=180)
    except OSError as e:
        raise ScoreError(f"can't run MuseScore at {exe}: {e.strerror}")
    except subprocess.TimeoutExpired:
        raise ScoreError("MuseScore didn't finish within 3 minutes")


def musescore_version():
    run = _run_musescore("--version")
    return (run.stdout + run.stderr).strip().splitlines()[-1]


def _check_output(out, force):
    if not out.parent.is_dir():
        raise ScoreError(f"no such folder: {out.parent}")
    if out.exists() and not force:
        raise ScoreError(f"{out} already exists and may hold your own edits. "
                         "Choose another name, or ask for it to be replaced.")


def convert(src, dst, force=False, options=()):
    """Have MuseScore convert between any two formats it supports. Returns the
    files made: PNG and SVG export makes one per page."""
    src, dst = Path(src), Path(dst)
    if not src.exists():
        raise ScoreError(f"no such file: {src}")
    if src.resolve() == dst.resolve():
        raise ScoreError("input and output are the same file")
    _check_output(dst, force)
    with tempfile.TemporaryDirectory() as tmp:
        # Export to a scratch folder so a failure never damages an existing file.
        run = _run_musescore(*options, "-o", Path(tmp) / dst.name, src)
        made = sorted(Path(tmp).iterdir(), key=lambda f: (len(f.name), f.name))
        if run.returncode or not made:
            raise ScoreError("MuseScore couldn't convert the file:\n" +
                             (run.stderr or run.stdout)[-1500:])
        targets = [dst.parent / f.name for f in made]
        for t in targets:
            _check_output(t, force)
        return [Path(shutil.move(str(f), str(t))) for f, t in zip(made, targets)]


def preview(src, dpi=100):
    """Every page of a score as PNG bytes."""
    with tempfile.TemporaryDirectory() as tmp:
        pages = convert(src, Path(tmp) / "page.png", options=("-r", dpi))
        return [_on_white(p) for p in pages]


def _on_white(png):
    """MuseScore exports black on transparent, which is unreadable on black."""
    page = Image.open(png).convert("RGBA")
    white = Image.new("RGBA", page.size, "white")
    out = io.BytesIO()
    Image.alpha_composite(white, page).convert("L").save(out, "PNG")
    return out.getvalue()


def create(spec, out, force=False):
    """Build a score file. An existing file is left alone unless force is set."""
    out = Path(out)
    if out.suffix not in (".mscz", ".musicxml"):
        raise ScoreError("output must end in .mscz or .musicxml")
    _check_output(out, force)
    score = build(spec)
    with tempfile.TemporaryDirectory() as tmp:
        xml = Path(tmp) / "score.musicxml"
        write_musicxml(score, xml)
        if out.suffix == ".musicxml":
            shutil.move(str(xml), str(out))
        else:
            convert(xml, out, force)
    return out
