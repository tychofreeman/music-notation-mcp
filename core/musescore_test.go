package core

import (
	"archive/zip"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// These tests build a .mscz and have MuseScore export it again, to check what
// MuseScore really made of it.

func needsMuseScore(t *testing.T) {
	t.Helper()
	if _, err := FindMuseScore(); err != nil {
		t.Skip("MuseScore not installed")
	}
	t.Parallel()
}

func example(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "examples", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// throughMuseScore returns MuseScore's own file, and its MusicXML export.
func throughMuseScore(t *testing.T, description []byte) (mscx, musicXML *element) {
	t.Helper()
	dir := t.TempDir()
	mscz, back := filepath.Join(dir, "s.mscz"), filepath.Join(dir, "back.musicxml")
	if err := Create(description, mscz, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Convert(mscz, back, false); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(mscz)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, ".mscx") {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			mscx = parseXML(t, r)
		}
	}
	f, err := os.Open(back)
	if err != nil {
		t.Fatal(err)
	}
	return mscx, parseXML(t, f)
}

// element is any XML element.
type element struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Text    string     `xml:",chardata"`
	Kids    []*element `xml:",any"`
}

func parseXML(t *testing.T, r io.ReadCloser) *element {
	t.Helper()
	defer r.Close()
	var e element
	if err := xml.NewDecoder(r).Decode(&e); err != nil {
		t.Fatal(err)
	}
	return &e
}

func (e *element) attr(name string) string {
	for _, a := range e.Attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// child returns the element at a path of names, or nil.
func (e *element) child(path ...string) *element {
	for _, name := range path {
		if e == nil {
			return nil
		}
		i := slices.IndexFunc(e.Kids, func(k *element) bool { return k.XMLName.Local == name })
		if i < 0 {
			return nil
		}
		e = e.Kids[i]
	}
	return e
}

func (e *element) text(path ...string) string {
	if c := e.child(path...); c != nil {
		return c.Text
	}
	return ""
}

func (e *element) number(path ...string) int {
	n, _ := strconv.Atoi(e.text(path...))
	return n
}

// all returns every element with this name, at any depth.
func (e *element) all(name string) []*element {
	var found []*element
	for _, k := range e.Kids {
		if k.XMLName.Local == name {
			found = append(found, k)
		}
		found = append(found, k.all(name)...)
	}
	return found
}

// sound is a note as heard: tied notes are one sound.
type sound struct {
	staff         int
	start, length Ticks // a grace note has no length
	midi          int
}

type heldNote struct {
	sound
	tied bool // to the next note
}

func joinTies(notes []heldNote) []sound {
	slices.SortStableFunc(notes, func(a, b heldNote) int { return int(a.start - b.start) })
	type end struct {
		staff int
		at    Ticks
		midi  int
	}
	held := map[end]int{} // index of the sound that a tie continues
	var sounds []sound
	for _, n := range notes {
		at := end{n.staff, n.start, n.midi}
		i, continues := held[at]
		if continues && n.length > 0 {
			delete(held, at)
			sounds[i].length += n.length
		} else {
			i = len(sounds)
			sounds = append(sounds, n.sound)
		}
		if n.tied {
			held[end{n.staff, n.start + n.length, n.midi}] = i
		}
	}
	slices.SortFunc(sounds, func(a, b sound) int {
		return slices.Compare([]int{a.staff, int(a.start), a.midi, int(a.length)}, []int{b.staff, int(b.start), b.midi, int(b.length)})
	})
	return sounds
}

// mark is something found while reading a staff, and when it happens.
type mark struct {
	staff int
	at    Ticks
	what  string
}

// readBack collects the notes, clefs and hairpins in a MusicXML file.
func readBack(root *element) (sounds []sound, clefs, hairpins []mark) {
	var notes []heldNote
	firstStaff := 0
	for _, part := range root.all("part") {
		var measureStart, at, noteStart Ticks
		scale, staves, transpose := Ticks(1), 1, 0
		for _, measure := range part.all("measure") {
			at = measureStart
			furthest := at
			for _, e := range measure.Kids {
				duration := Ticks(e.number("duration")) * scale
				staff := firstStaff + max(e.number("staff"), 1) - 1
				switch e.XMLName.Local {
				case "attributes":
					if d := e.number("divisions"); d > 0 {
						scale = Quarter / Ticks(d)
					}
					staves = max(staves, e.number("staves"))
					if t := e.child("transpose"); t != nil {
						transpose = t.number("chromatic") + 12*t.number("octave-change")
					}
					for _, c := range e.all("clef") {
						number, _ := strconv.Atoi(c.attr("number"))
						clefs = append(clefs, mark{firstStaff + max(number, 1) - 1, at, c.text("sign") + c.text("line")})
					}
				case "direction":
					if w := e.child("direction-type", "wedge"); w != nil {
						hairpins = append(hairpins, mark{staff, at, w.attr("type")})
					}
				case "backup":
					at -= duration
				case "forward":
					at += duration
				case "note":
					if e.child("chord") == nil {
						noteStart = at
						at += duration
					}
					if p := e.child("pitch"); p != nil {
						midi := 12 + Pitch{Step: strings.Index("CDEFGAB", p.text("step")), Alter: p.number("alter"), Octave: p.number("octave")}.semitones() + transpose
						tied := slices.ContainsFunc(e.all("tie"), func(t *element) bool { return t.attr("type") == "start" })
						notes = append(notes, heldNote{sound{staff, noteStart, duration, midi}, tied})
					}
				}
				furthest = max(furthest, at)
			}
			measureStart = furthest
		}
		firstStaff += staves
	}
	return joinTies(notes), clefs, hairpins
}

// described lists the notes straight from the description.
func described(t *testing.T, description []byte) []sound {
	t.Helper()
	score, err := Parse(description)
	if err != nil {
		t.Fatal(err)
	}
	var notes []heldNote
	number := 0
	for _, part := range score.Parts {
		for _, staff := range part.Staves {
			var measureStart Ticks
			for m, voices := range staff.Measures {
				for _, events := range voices {
					at := measureStart
					for _, e := range events {
						for _, p := range e.Pitches {
							notes = append(notes, heldNote{sound{number, at, e.Length, 12 + p.semitones()}, e.Tied})
						}
						at += e.Length
					}
				}
				measureStart += score.Measures[m].Length
			}
			number++
		}
	}
	return joinTies(notes)
}

func TestNotesSurviveMuseScore(t *testing.T) {
	needsMuseScore(t)
	solo := func(instrument, key string, measures ...string) []byte {
		return describe(fields{"key": key, "parts": []any{fields{"name": instrument, "measures": measures}}})
	}
	for name, description := range map[string][]byte{
		"new notation": example(t, "new-notation.json"),
		"example":      example(t, "evening-study.json"),
		"voice accidentals": cello(nil, "F#3:h F3:h | F3:q F#3:q r:h", "[C3 E3]:h.~ [C3 E3]:q | A2:w",
			"E3:e/3 F3:e/3 G3:e/3 C4:h. | C3:h.~ C3:q"),
		"four voices": cello(nil, "C4:w | G3:h A3:h | E3:w | C3:w", "R", "C4:w"),
		"clarinet":    solo("Clarinet", "Bb major", "Bb3:q C4:q D4:q F4:q", "Bb4:w"),
		"respelled":   solo("Clarinet", "F# major", "F#4:q A#4:q E#4:q B##4:q"),
		"octaves":     solo("Contrabass", "C major", "E2:h G#2:h"),
		"alto sax":    solo("Alto Sax", "Eb major", "Eb4:h G4:q F#4:q"),
		"compound": cello(fields{"time": "6/8", "changes": []any{fields{"measure": 3, "time": "2/4", "key": "Eb major"}}},
			"C3:e D3:e E3:e F3:q.", "Bb2:q. F##3:q.", "C3:q D3:q"),
		"accidentals": cello(fields{"key": "G major"}, "F#3:q F3:q F#3:q Bbb2:q", "[C3 G3]:h~ [C3 G3]:h"),
		"triplets":    cello(nil, "C3:q/3 D3:e/3 E3:s/3 F3:s/3 G3:e/3 A3:e/3 C3:e./3 D3:s/3 E3:e/3 r:q"),
		"repeats": cello(fields{"changes": []any{fields{"measure": 1, "repeat_start": true},
			fields{"measure": 2, "repeat_end": true}}}, "C3:w{lyric=la}", "D3:w{finger=4}"),
		"tuplets": cello(nil, "C3:e/5 D3:e/5 E3:e/5 F3:e/5 G3:e/5 A3:q/3 G3:e/3 A3:e/3 G3:q/3",
			"C3:s/6 D3:s/6 E3:s/6 F3:s/6 G3:s/6 A3:s/6 C3:s/7 D3:s/7 E3:s/7 F3:s/7 G3:s/7 A3:s/7 B3:s/7 C3:t/9 D3:t/9 E3:t/9 F3:t/9 G3:t/9 A3:t/9 B3:t/9 C4:t/9 D4:t/9 r:q",
			"C3:q/3:2q D3:e/3:2q E3:e/3:2q F3:q/3:2q C3:q/3 D3:q/3 E3:q/3",
			"C3:s/11 D3:s/11 E3:s/11 F3:s/11 G3:s/11 A3:s/11 B3:s/11 C3:e/11 D3:s/11 E3:s/11 C3:q./5 D3:e/5 [E3 G3]:e/5"),
		"duplets": cello(fields{"time": "6/8"}, "C3:e/2 D3:e/2 E3:e/4 F3:e/4 G3:e/4 A3:e/4", "C3:e/5:3 D3:e/5:3 E3:e/5:3 F3:e/5:3 G3:e/5:3 C3:q."),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, back := throughMuseScore(t, description)
			got, _, _ := readBack(back)
			if want := described(t, description); !sameSounds(got, want) {
				t.Errorf("got  %v\nwant %v", got, want)
			}
		})
	}
}

func TestMarkingsSurviveMuseScore(t *testing.T) {
	needsMuseScore(t)
	_, back := throughMuseScore(t, cello(fields{"tempo": 72, "tempo_text": "Largo"},
		"(C3:q{up,stacc,p,text=pizz.} D3:q{down,ten}) E3:q{acc,finger=2} F3:q{marc,ferm,lyric=la}"))
	for _, name := range []string{"up-bow", "down-bow", "staccato", "tenuto", "accent", "strong-accent",
		"fermata", "fingering", "slur", "p"} {
		if len(back.all(name)) == 0 {
			t.Errorf("no %s", name)
		}
	}
	var texts []string
	for _, e := range append(back.all("words"), back.all("text")...) {
		texts = append(texts, strings.TrimSpace(e.Text))
	}
	for _, want := range []string{"pizz.", "la", "Largo"} {
		if !slices.Contains(texts, want) {
			t.Errorf("no %q in %q", want, texts)
		}
	}
	if !slices.ContainsFunc(back.all("sound"), func(e *element) bool { return e.attr("tempo") == "72" }) {
		t.Error("the tempo isn't 72")
	}
}

func TestNewNotationInMuseScore(t *testing.T) {
	needsMuseScore(t)
	mscx, back := throughMuseScore(t, example(t, "new-notation.json"))
	_, clefs, hairpins := readBack(back)

	t.Run("hairpins", func(t *testing.T) {
		q := Quarter
		want := []mark{
			{0, 0, "crescendo"}, {0, 4 * q, "stop"}, {0, 6 * q, "diminuendo"}, {0, 8 * q, "stop"},
			{0, 8 * q, "crescendo"}, {0, 12 * q, "stop"}, {0, 12 * q, "diminuendo"}, {0, 16 * q, "stop"},
			{0, 20 * q, "crescendo"}, {0, 24 * q, "stop"},
			{1, 16 * q, "crescendo"}, {1, 20 * q, "stop"},
		}
		if !reflect.DeepEqual(hairpins, want) {
			t.Errorf("got  %v\nwant %v", hairpins, want)
		}
	})
	t.Run("clefs", func(t *testing.T) {
		q := Quarter
		want := []mark{{0, 0, "F4"}, {0, 8 * q, "C4"}, {0, 18 * q, "F4"},
			{1, 0, "G2"}, {2, 0, "F4"}, {2, 11 * q, "G2"}, {2, 16 * q, "F4"}}
		if !reflect.DeepEqual(clefs, want) {
			t.Errorf("got  %v\nwant %v", clefs, want)
		}
	})
	t.Run("grace notes", func(t *testing.T) {
		if n := len(mscx.all("acciaccatura")); n != 1 {
			t.Errorf("%d with a slash, want 1", n)
		}
		if n := len(mscx.all("appoggiatura")) + len(mscx.all("grace16")); n != 2 {
			t.Errorf("%d without a slash, want 2", n)
		}
	})
	t.Run("endings appear once", func(t *testing.T) {
		var got []string
		for _, v := range mscx.all("Volta") {
			got = append(got, v.text("endings"))
		}
		if !slices.Equal(got, []string{"1", "2"}) {
			t.Errorf("got %q", got)
		}
		if len(mscx.all("endRepeat")) == 0 {
			t.Error("no end-repeat sign")
		}
	})
	// The lower staff's first voice must be MuseScore's voice 1, or stems flip.
	t.Run("piano staves use their own first voice", func(t *testing.T) {
		var lower *element
		for _, s := range mscx.child("Score").Kids {
			if s.XMLName.Local == "Staff" && s.attr("id") == "3" {
				lower = s
			}
		}
		var pitches []string
		for i, m := range lower.all("Measure") {
			first := m.child("voice")
			for _, r := range first.all("Rest") {
				if r.child("visible") != nil {
					t.Errorf("measure %d has a hidden rest in voice 1", i+1)
				}
			}
			if i == 4 {
				for _, p := range first.all("pitch") {
					pitches = append(pitches, p.Text)
				}
			}
		}
		if !slices.Equal(pitches, []string{"55"}) {
			t.Errorf("voice 1 of measure 5 has %q, want G3", pitches)
		}
	})
}

// sameSounds allows for MusicXML's rounding: MuseScore exports lengths in
// 480ths of a quarter note, which few tuplets fit, so that starts can drift by
// a few of them. A 32nd note is 60.
func sameSounds(got, want []sound) bool {
	close := func(a, b Ticks) bool { return max(a-b, b-a) <= 5*Quarter/480 }
	return slices.EqualFunc(got, want, func(a, b sound) bool {
		return a.staff == b.staff && a.midi == b.midi && close(a.start, b.start) && close(a.length, b.length)
	})
}
