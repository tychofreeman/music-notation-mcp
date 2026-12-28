import json
import xml.etree.ElementTree as ET
import zipfile
from fractions import Fraction
from pathlib import Path

import pytest
from music21 import converter

from musetool import core as mt

HERE = Path(__file__).parent
try:
    mt.find_musescore()
    HAVE_MUSESCORE = True
except mt.ScoreError:
    HAVE_MUSESCORE = False
needs_musescore = pytest.mark.skipif(not HAVE_MUSESCORE, reason="MuseScore not installed")


def one(*measures, **extra):
    return {"parts": [{"name": "Cello", "clef": "bass", "measures": list(measures)}], **extra}


def problems(spec):
    with pytest.raises(mt.ScoreError) as e:
        mt.validate(spec)
    return e.value.problems


def merged(notes):
    """Sorted [part, start, length, midi] rows, with tied notes joined.
    Takes (part, start, length, midi, tied to the next note)."""
    out, held = [], {}
    for part, start, length, midi, tied in sorted(notes):
        row = held.pop((part, start, midi), None)
        if row:
            row[2] += length
        else:
            row = [part, start, length, midi]
            out.append(row)
        if tied:
            held[part, start + length, midi] = row
    return sorted(out)


def sounding(score):
    """What a score plays: its notes, and its grace notes."""
    notes, graces = [], []
    for i, p in enumerate(score.toSoundingPitch().parts):
        for n in p.flatten().notes:
            start = Fraction(n.offset).limit_denominator(96)
            for one in n.notes if n.isChord else [n]:
                if n.duration.isGrace:
                    graces.append((i, start, one.pitch.midi))
                    continue
                tied = one.tie is not None and one.tie.type != "stop"
                length = Fraction(n.quarterLength).limit_denominator(96)
                notes.append((i, start, length, one.pitch.midi, tied))
    return merged(notes), sorted(graces)


def described(spec):
    """The same, straight from the description."""
    v, notes, graces = mt.validate(spec), [], []
    for i, s in enumerate(v["staves"]):
        t = Fraction(0)
        for voices, length in zip(s["measures"], v["expected"]):
            for events in voices:
                at = t
                for e in events or []:
                    for p in e["pitches"]:
                        midi = mt.note.Note(p).pitch.midi
                        if e["grace"]:
                            graces.append((i, at, midi))
                        else:
                            notes.append((i, at, e["length"], midi, e["tie"]))
                    at += e["length"]
            t += length
    return merged(notes), sorted(graces)


def test_reports_all_problems_at_once():
    found = problems(one("C3:q", "C3:w", "H3:w", "C3:w C3:q"))
    assert len(found) == 3
    assert "measure 1" in found[0] and "3 short" in found[0]
    assert "measure 3" in found[1]
    assert "1 over" in found[2]


@pytest.mark.parametrize("measures, expect", [
    (["(C3:w"], "never closed"),
    (["C3:w)"], "never opened"),
    (["C3:w~", "D3:w"], "same pitch"),
    (["C3:w~"], "leading nowhere"),
    (["C3:e/3 D3:e/3 E3:h."], "beats"),
    (["C3:w{loud}"], "unknown marking"),
    (["C3:w | C3:h"], "voice 2: has 2 quarter-note beats"),
    (["C3:w | H3:w"], "voice 2: can't read"),
    (["C3:w |"], "voice 2: is empty"),
    (["C3:w | C3:w | C3:w | C3:w | C3:w"], "at most 4"),
    (["C3:w | E3:w~", "C3:w"], "voice 2: the tie from measure 1 continues"),
    (["C3:w{<}"], "never closed"),
    (["C3:w{!}"], "never opened"),
    (["C3:w D3:e{grace}"], "before a note in the same measure"),
    (["D3:e{grace} r:w"], "not a rest"),
    (["D3:e{grace,mf} C3:w"], "only articulations"),
    (["C3:w{clef=soprano}"], "unknown clef"),
    (["C3:w{clef=tenor}"], "opening clef"),
    (["C3:w", "C3:w | E3:w{clef=tenor}"], "first voice"),
])
def test_bad_notation(measures, expect):
    assert any(expect in p for p in problems(one(*measures)))


def test_bad_structure():
    assert any("clef" in p for p in problems({"parts": [{"name": "Cello", "clef": "x", "measures": ["R"]}]}))
    assert any("unknown instrument" in p for p in problems({"parts": [{"name": "Zorp", "measures": ["R"]}]}))
    assert any("different numbers" in p for p in problems({"parts": [
        {"name": "Cello", "measures": ["R"]}, {"name": "Violin", "measures": ["R", "R"]}]}))
    assert any("unknown field" in p for p in problems(one("R", tittle="x")))


@pytest.mark.parametrize("endings, expect", [
    ([{"number": 1, "from": 2}], "repeat_end"),
    ([{"number": 1, "from": 2}, {"number": 3, "from": 3}], "in order"),
    ([{"number": 1, "from": 1, "to": 2}, {"number": 2, "from": 2}], "overlap"),
    ([{"number": 1, "from": 2, "to": 9}], "between 1 and 3"),
    ([{"number": "1", "from": 2}], "positive number"),
])
def test_bad_endings(endings, expect):
    assert any(expect in p for p in problems(one("R", "R", "R", endings=endings)))


def test_a_new_dynamic_or_hairpin_ends_the_open_one():
    mt.validate(one("C3:q{p,<} D3:q{f,>} E3:q{<} F3:q{ff}"))


def test_wont_overwrite(tmp_path):
    f = tmp_path / "a.musicxml"
    mt.create(one("C3:w"), f)
    with pytest.raises(mt.ScoreError, match="already exists"):
        mt.create(one("C3:w"), f)
    mt.create(one("D3:w"), f, force=True)


NEW = json.loads((HERE.parent / "examples" / "new-notation.json").read_text())
CASES = {
    "new notation": NEW,
    "voice accidentals": one("F#3:h F3:h | F3:q F#3:q r:h", "[C3 E3]:h.~ [C3 E3]:q | A2:w",
                             "E3:e/3 F3:e/3 G3:e/3 C4:h. | C3:h.~ C3:q"),
    "four voices": one("C4:w | G3:h A3:h | E3:w | C3:w", "R", "C4:w"),
    "example": json.loads((HERE.parent / "examples" / "evening-study.json").read_text()),
    "clarinet": {"key": "Bb major", "parts": [{"name": "Clarinet", "measures": ["Bb3:q C4:q D4:q F4:q", "Bb4:w"]}]},
    "compound": one("C3:e D3:e E3:e F3:q.", "Bb2:q. F##3:q.", "C3:q D3:q", time="6/8",
                    changes=[{"measure": 3, "time": "2/4", "key": "Eb major"}]),
    "accidentals": one("F#3:q F3:q F#3:q Bbb2:q", "[C3 G3]:h~ [C3 G3]:h", key="G major"),
    "repeats": one("C3:w{lyric=la}", "D3:w{finger=4}", changes=[
        {"measure": 1, "repeat_start": True}, {"measure": 2, "repeat_end": True}]),
}


@needs_musescore
@pytest.mark.parametrize("name", CASES)
def test_notes_survive_musescore(name, tmp_path):
    """Build .mscz, have MuseScore export it again, compare every note."""
    mscz, back = tmp_path / "s.mscz", tmp_path / "back.musicxml"
    mt.create(CASES[name], mscz)
    mt.convert(mscz, back)
    assert sounding(converter.parse(back)) == described(CASES[name])


@needs_musescore
def test_markings_survive_musescore(tmp_path):
    spec = one("(C3:q{up,stacc,p,text=pizz.} D3:q{down,ten}) E3:q{acc,finger=2} F3:q{marc,ferm,lyric=la}",
               tempo=72, tempo_text="Largo")
    mt.create(spec, tmp_path / "s.mscz")
    mt.convert(tmp_path / "s.mscz", tmp_path / "s.musicxml")
    xml = (tmp_path / "s.musicxml").read_text()
    for want in ("<up-bow", "<down-bow", "<staccato", "<tenuto", "<accent", "<strong-accent",
                 "<fermata", "<fingering", "<slur", "<p/>", ">pizz.<", ">la<", ">Largo<", 'tempo="72"'):
        assert want in xml, want


@pytest.fixture(scope="module")
def new_notation(tmp_path_factory):
    """The example, saved by MuseScore: its own file, and its MusicXML export."""
    d = tmp_path_factory.mktemp("new")
    mt.create(NEW, d / "s.mscz")
    mt.convert(d / "s.mscz", d / "s.musicxml")
    with zipfile.ZipFile(d / "s.mscz") as z:
        [name] = [n for n in z.namelist() if n.endswith(".mscx")]
        return ET.fromstring(z.read(name)), converter.parse(d / "s.musicxml")


@needs_musescore
def test_hairpins(new_notation):
    parts = new_notation[1].parts
    got = [(i, type(w).__name__, w.getFirst().getOffsetInHierarchy(p),
            w.getLast().getOffsetInHierarchy(p) + w.getLast().quarterLength)
           for i, p in enumerate(parts) for w in p.recurse().getElementsByClass("DynamicWedge")]
    assert sorted(got) == [
        (0, "Crescendo", 0, 4), (0, "Crescendo", 8, 12), (0, "Crescendo", 20, 24),
        (0, "Diminuendo", 6, 8), (0, "Diminuendo", 12, 16), (1, "Crescendo", 16, 20)]


@needs_musescore
def test_clef_changes(new_notation):
    got = [[(c.getOffsetInHierarchy(p), c.name) for c in p.recurse().getElementsByClass("Clef")][1:]
           for p in new_notation[1].parts]
    assert got == [[(8, "tenor"), (18, "bass")], [], [(11, "treble"), (16, "bass")]]


@needs_musescore
def test_grace_note_kinds(new_notation):
    root = new_notation[0]
    assert len(root.findall(".//acciaccatura")) == 1
    assert len(root.findall(".//appoggiatura")) + len(root.findall(".//grace16")) == 2


@needs_musescore
def test_endings_appear_once(new_notation):
    voltas = [v.findtext("endings") for v in new_notation[0].iter("Volta")]
    assert voltas == ["1", "2"]
    assert len(new_notation[0].findall(".//Staff/Measure/endRepeat")) >= 1


@needs_musescore
def test_piano_staves_use_their_own_first_voice(new_notation):
    """The lower staff's first voice must be MuseScore's voice 1, or stems flip."""
    lower = new_notation[0].findall("./Score/Staff")[2]
    first = [m.find("voice") for m in lower.findall("Measure")]
    assert not [v for v in first if v.find(".//Rest/visible") is not None]
    assert [n.text for n in first[4].iter("pitch")] == ["55"]
