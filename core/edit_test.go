package core

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// resaved changes a score's .mscx, then has MuseScore open and save it, as it
// would after someone edited it there.
func resaved(t *testing.T, description []byte, change ...string) string {
	t.Helper()
	dir := t.TempDir()
	made, edited, saved := filepath.Join(dir, "made.mscx"), filepath.Join(dir, "edited.mscx"), filepath.Join(dir, "saved.mscz")
	xml := filepath.Join(dir, "made.musicxml")
	if err := Create(description, xml, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Convert(xml, made, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(made)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(text, change[i]) {
			t.Fatalf("no %q in the score", change[i])
		}
		text = strings.Replace(text, change[i], change[i+1], 1)
	}
	if err := os.WriteFile(edited, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Convert(edited, saved, false); err != nil {
		t.Fatal(err)
	}
	return saved
}

func editText(part string, first int, measures ...any) []byte {
	data, err := json.Marshal(fields{"part": part, "first_measure": first, "measures": measures})
	if err != nil {
		panic(err)
	}
	return data
}

// edited applies an edit, and has MuseScore open and save the result.
func edited(t *testing.T, path string, edit []byte) (*EditResult, string) {
	t.Helper()
	dir := t.TempDir()
	out, again := filepath.Join(dir, "out.mscz"), filepath.Join(dir, "again.mscz")
	result, err := EditPart(path, edit, out, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Convert(out, again, false); err != nil {
		t.Fatal(err)
	}
	return result, again
}

func textsOf(t *testing.T, path, part string) []string {
	t.Helper()
	read, err := ReadPart(path, part, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, m := range read.Measures {
		if m == nil {
			texts = append(texts, "")
		} else {
			texts = append(texts, *m)
		}
	}
	return texts
}

func mscxOf(t *testing.T, path string) string {
	t.Helper()
	f, err := openScore(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(f.mscx)
}

// duet has a sax, whose part is the one to edit, over a cello.
func duet(sax ...string) []byte {
	var cello []string
	for range sax {
		cello = append(cello, "C3:h{p,<} G2:q{!} C3:q")
	}
	return describe(fields{"key": "D major", "parts": []any{
		fields{"name": "Sax", "instrument": "Baritone Saxophone", "clef": "treble", "measures": sax},
		fields{"name": "Cello", "clef": "bass", "measures": cello}}})
}

func TestEdits(t *testing.T) {
	needsMuseScore(t)
	base := []string{"C3:q E3:q D3:q G3:q", "D3:h (F#3:h~", "F#3:h E3:h)", "D3:q{<} E3:q F#3:q G3:q", "A3:w{f}", "R", "D3:h{clef=bass} F3:h"}
	for name, c := range map[string]struct {
		first    int
		measures []any
		want     []string // from the first measure on, or nil for the same
	}{
		"notes":                  {1, []any{"D3:q{stacc} C3:q G2:q A2:e B2:e"}, nil},
		"tuplets":                {6, []any{"D3:e/5 E3:e/5 F#3:e/5 G3:e/5 A3:e/5 B3:q/3 A3:e/3 A3:q"}, nil},
		"one chord, two voices":  {5, []any{"[D3 A3]:h{f} A3:h | D3:q C3:q r:h"}, nil},
		"a tie into what stays":  {2, []any{"D3:q (E3:q F#3:h~"}, nil},
		"a tie and slur removed": {2, []any{"D3:h F#3:h", "F#3:h E3:h"}, nil},
		"a new tie":              {1, []any{"C3:q E3:q F#3:q D3:q~"}, nil},
		"a hairpin moved":        {4, []any{"D3:q E3:q F#3:q{>} G3:q"}, nil},
		"a hairpin removed":      {4, []any{"D3:q E3:q F#3:q G3:q"}, nil},
		"a hairpin added":        {6, []any{"D3:h E3:h{<,!}"}, nil},
		"a clef moved":           {6, []any{"D3:h D3:h{clef=bass}", "D3:h F3:h"}, nil},
		"a clef added":           {5, []any{"A3:w{clef=tenor,f}"}, nil},
		"some left alone":        {1, []any{nil, "D3:h (E3:h", "F#3:h E3:h)", nil, "R"}, []string{base[0], "D3:h (E3:h", "F#3:h E3:h)", base[3], "R"}},
		"nothing":                {1, []any{base[0]}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			needsMuseScore(t)
			path := resaved(t, duet(base...))
			want := slices.Clone(base)
			for i := range c.measures {
				if c.want != nil {
					want[c.first-1+i] = c.want[i]
				} else {
					want[c.first-1+i] = c.measures[i].(string)
				}
			}
			if name == "some left alone" { // nothing ends the hairpin any more
				want[3] = "D3:q{<} E3:q F#3:q G3:q{!}"
				c.measures[3] = want[3]
			}
			_, again := edited(t, path, editText("sax", c.first, c.measures...))
			if got := textsOf(t, again, "Sax"); !slices.Equal(got, want) {
				t.Errorf("\n got %q\nwant %q", got, want)
			}
			if got, want := textsOf(t, again, "Cello"), textsOf(t, path, "Cello"); !slices.Equal(got, want) {
				t.Errorf("the cello changed:\n got %q\nwant %q", got, want)
			}

			// MuseScore's own export must agree about the notes.
			back := filepath.Join(t.TempDir(), "back.musicxml")
			if _, err := Convert(again, back, false); err != nil {
				t.Fatal(err)
			}
			r, err := os.Open(back)
			if err != nil {
				t.Fatal(err)
			}
			got, _, _ := readBack(parseXML(t, r))
			if want := described(t, duet(want...)); !sameSounds(got, want) {
				t.Errorf("MuseScore plays\n     %v\nwant %v", got, want)
			}
		})
	}
}

// A score with things that the notation has no way to write.
func decorated(t *testing.T) string {
	t.Helper()
	at := func(fraction, element string) string {
		back := "-" + fraction
		return "<location><fractions>" + fraction + "</fractions></location>" + element + "<location><fractions>" + back + "</fractions></location>"
	}
	firstRest, d3 := "<durationType>measure</durationType>", "<pitch>50</pitch>"
	return resaved(t, describe(fields{"parts": []any{fields{"name": "Cello", "clef": "bass", "measures": []string{
		"D3:h E3:h", "F3:q G3:q A3:h", "C3:q D3:q E3:h | r:h C2:h", "G3:w", "R"}}}}),
		// a tremolo and a chord symbol on the first note, and one halfway through it
		"<durationType>half</durationType>", "<durationType>half</durationType><Tremolo><subtype>r8</subtype></Tremolo>",
		"<Chord>", "<Harmony><root>16</root><name>m7</name></Harmony>"+at("1/8", "<StaffText><style>Expression</style><text>on <b>D</b></text></StaffText>")+"<Chord>",
		// a red note, with a glissando to the next measure
		d3, "<color r=\"255\" g=\"0\" b=\"0\" a=\"255\"/><Spanner type=\"Glissando\"><Glissando><subtype>1</subtype></Glissando><next><location><fractions>1/2</fractions></location></next></Spanner>"+d3,
		"<pitch>52</pitch>", "<Spanner type=\"Glissando\"><prev><location><fractions>-1/2</fractions></location></prev></Spanner><pitch>52</pitch>",
		// a pedal line under measures 1 and 2
		"<Harmony>", "<Spanner type=\"Pedal\"><Pedal><beginText>Ped.</beginText></Pedal><next><location><measures>2</measures></location></next></Spanner><Harmony>",
		"<pitch>57</pitch>\n              <tpc>17</tpc>\n              </Note>\n            </Chord>", "<pitch>57</pitch>\n              <tpc>17</tpc>\n              </Note>\n            </Chord><Spanner type=\"Pedal\"><prev><location><measures>-2</measures></location></prev></Spanner>",
		// a rest deleted from the second voice, and a line break
		"<voice>\n          <Rest>\n            <durationType>half</durationType>\n            </Rest>", "<voice><location><fractions>1/2</fractions></location>",
		firstRest, "<visible>0</visible>"+firstRest,
	)
}

func TestEditKeepsTheRest(t *testing.T) {
	needsMuseScore(t)
	path := decorated(t)
	before := mscxOf(t, path)
	for _, name := range []string{"Tremolo", "Harmony", "color", "Glissando", "Pedal", "visible"} {
		if !strings.Contains(before, "<"+name) {
			t.Errorf("the test score has no %s", name)
		}
	}
	read, err := ReadPart(path, "", 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(read.NotShown, "; "); !strings.Contains(got, "chord symbol") || !strings.Contains(got, "tremolo") || !strings.Contains(got, "pedal") {
		t.Errorf("reading doesn't mention what it leaves out: %s", got)
	}

	// New markings on the same notes, and new notes in the second half.
	result, again := edited(t, path, editText("", 1, "D3:h{p,stacc} E3:h{acc}", "F3:h{ff} A3:h", "C3:q D3:e E3:e E3:h | r:h C2:q D2:q"))
	after := mscxOf(t, again)
	for _, name := range []string{"Tremolo", "Harmony", "color", "Spanner type=\"Glissando\"", "Spanner type=\"Pedal\"", "visible", "StaffText"} {
		if got, want := strings.Count(after, "<"+name), strings.Count(before, "<"+name); got != want {
			t.Errorf("%s: %d before, %d after", name, want, got)
		}
	}
	if !strings.Contains(after, "on <b>D</b>") || result.Lost != nil {
		t.Errorf("lost %v", result.Lost)
	}
	if got := strings.Count(after, "<Rest>"); got != 1 { // only the whole-measure one
		t.Errorf("%d rests: the deleted rest came back", got)
	}

	// Taking the first note away takes the tremolo and both ends of the
	// glissando, and nothing else.
	result, again = edited(t, path, editText("", 1, "C3:h E3:h"))
	after = mscxOf(t, again)
	if strings.Contains(after, "Glissando") || strings.Contains(after, "Tremolo") || !strings.Contains(after, "<Harmony>") {
		t.Error("the wrong things stayed")
	}
	if got := strings.Join(result.Lost, "; "); got != "measure 1: color, glissando, tremolo" {
		t.Errorf("lost: %s", got)
	}
}

// Measures outside the edit, and everything outside the staff, stay the same
// to the byte.
func TestEditTouchesNothingElse(t *testing.T) {
	needsMuseScore(t)
	path := resaved(t, duet("D3:w", "E3:w", "F#3:w", "G3:w"))
	out := filepath.Join(t.TempDir(), "out.mscz")
	if _, err := EditPart(path, editText("Sax", 3, "A3:w"), out, false); err != nil {
		t.Fatal(err)
	}
	before, after := mscxOf(t, path), mscxOf(t, out)
	start := strings.Index(before, "<pitch>54</pitch>")
	voice := strings.LastIndex(before[:start], "<voice>")
	rest := before[start+strings.Index(before[start:], "</voice>"):]
	if !strings.HasPrefix(after, before[:voice]) || !strings.HasSuffix(after, rest) {
		t.Error("something else changed")
	}
	if !strings.Contains(after, "<pitch>57</pitch>") {
		t.Error("the new note is missing")
	}
}

func TestEditDrums(t *testing.T) {
	needsMuseScore(t)
	path := resaved(t, describe(fields{"parts": []any{fields{"name": "Drums", "measures": []string{"hihat:h [snare hihat]:h | kick:w", "R"}}}}))
	want := []string{"[crash hihat]:q tom1:q snare:h | kick:h r:h", "R"}
	_, again := edited(t, path, editText("Drums", 1, want[0]))
	if got := textsOf(t, again, "Drums"); plainer(t, got[0], true) != "[hihat crash]:q tom1:q snare:h | kick:h r:h" && got[0] != want[0] {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(mscxOf(t, again), `<Drum pitch="50">`) {
		t.Error("the new drum isn't in the drum set")
	}
}

func TestEditInConcertPitch(t *testing.T) {
	needsMuseScore(t)
	path := resaved(t, duet("D3:w", "E3:w"), "<Style>", "<Style><concertPitch>1</concertPitch>")
	_, again := edited(t, path, editText("Sax", 2, "F#3:h F3:h"))
	if got := textsOf(t, again, "Sax"); got[1] != "F#3:h F3:h" {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(mscxOf(t, again), "<tpc>20</tpc>\n              <tpc2>23</tpc2>") {
		t.Error("the written pitch is wrong")
	}
}

func TestBadEdits(t *testing.T) {
	needsMuseScore(t)
	path := resaved(t, duet("D3:w", "E3:w~", "E3:w", "G3:w"))
	for name, c := range map[string]struct {
		edit []byte
		want []string
	}{
		"every problem at once":  {editText("Sax", 1, "D3:h", "E3:q", nil, "H3:w"), []string{"measure 1: has 2 quarter-note beats", "measure 2: has 1 ", "can't read"}},
		"a tie to another pitch": {editText("Sax", 3, "F3:w"), []string{"measure 3: the tie from measure 2 doesn't reach the same pitch"}},
		"past the end":           {editText("Sax", 4, "D3:w", "D3:w"), []string{"the score has only 4"}},
		"no such part":           {editText("Oboe", 1, "D3:w"), []string{"1. Sax, 2. Cello"}},
		"no part":                {editText("", 1, "D3:w"), []string{"say which part"}},
		"no measures":            {editText("Sax", 0), []string{"first_measure", "at least one"}},
		"strings":                {editText("Sax", 1, "D3:w{string=1}"), []string{"string"}},
	} {
		t.Run(name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out.mscz")
			_, err := EditPart(path, c.edit, out, false)
			if err == nil {
				t.Fatal("it was accepted")
			}
			for _, want := range c.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q isn't in: %v", want, err)
				}
			}
			if exists(out) {
				t.Error("it wrote a file")
			}
		})
	}
}

func TestEditWontOverwrite(t *testing.T) {
	needsMuseScore(t)
	path := resaved(t, duet("D3:w"))
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EditPart(path, editText("Sax", 1, "E3:w"), path, false); err == nil {
		t.Error("it replaced the score without being told to")
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(before, now) {
		t.Error("the score changed")
	}
	if _, err := EditPart(path, editText("Sax", 1, "E3:w"), path, true); err != nil {
		t.Error(err)
	}
	if got := textsOf(t, path, "Sax"); got[0] != "E3:w" {
		t.Errorf("got %q", got)
	}
}

func TestDescribe(t *testing.T) {
	needsMuseScore(t)
	o, err := Describe(resaved(t, duet("D3:w", "E3:w")))
	if err != nil {
		t.Fatal(err)
	}
	if o.Measures != 2 || len(o.Parts) != 2 || o.Parts[0].Name != "Sax" || !strings.Contains(o.Parts[0].Pitch, "C4 is printed as A5") ||
		len(o.Changes) != 1 || o.Changes[0].Key != "D major" || o.Changes[0].Time != "4/4" {
		t.Errorf("got %+v", o)
	}
}

// Pickups, changes of time and key, measures of odd lengths, and rests that
// MuseScore shows as one.
func TestEditOddMeasures(t *testing.T) {
	needsMuseScore(t)
	treble := []string{"G4:q", "C5:h E5:q", "R", "R", "Bb4:e C5:e D5:e", "C5:w"}
	bass := []string{"r:q", "C3:h. | r:h G2:q", "R", "R", "F3:q.", "C3:w"}
	path := resaved(t, describe(fields{"time": "3/4", "pickup": 1, "parts": []any{fields{"name": "Piano", "staves": []any{
		fields{"clef": "treble", "measures": treble}, fields{"clef": "bass", "measures": bass}}}},
		"changes": []any{fields{"measure": 5, "time": "3/8", "key": "F major"}, fields{"measure": 6, "time": "4/4", "rehearsal": "A"}}}),
		"<Style>", "<Style><createMultiMeasureRests>1</createMultiMeasureRests>")
	if !strings.Contains(mscxOf(t, path), "multiMeasureRest") {
		t.Log("MuseScore didn't save the multi-measure rest")
	}
	edit := describe(fields{"part": "Piano", "staff": 2, "first_measure": 1,
		"measures": []any{"C3:q", nil, "C3:q D3:q E3:q", nil, "F3:e/2 G3:e/2", "[C3 G3]:w{ferm}"}})
	result, again := edited(t, path, edit)
	if want := []int{1, 3, 5, 6}; !slices.Equal(result.Changed, want) {
		t.Errorf("changed %v, want %v", result.Changed, want)
	}
	for staff, want := range [][]string{treble, {"C3:q", bass[1], "C3:q D3:q E3:q", "R", "F3:e/2 G3:e/2", "[C3 G3]:w{ferm}"}} {
		read, err := ReadPart(again, "Piano", staff+1, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		for i, m := range read.Measures {
			if m == nil || *m != want[i] {
				t.Errorf("staff %d measure %d: got %v, want %s", staff+1, i+1, read.Measures[i], want[i])
			}
		}
	}
}

func TestEditRefusesWhatItWouldBreak(t *testing.T) {
	needsMuseScore(t)
	guitar := describe(fields{"parts": []any{fields{"name": "Guitar", "tab": "linked", "measures": []string{"E3:w"}}}})
	path := filepath.Join(t.TempDir(), "guitar.mscz")
	if err := Create(guitar, path, false); err != nil {
		t.Fatal(err)
	}
	if read, err := ReadPart(path, "Guitar", 1, 0, 0); err != nil || *read.Measures[0] != "E3:w" {
		t.Errorf("read %+v, %v", read, err)
	}
	out := filepath.Join(t.TempDir(), "out.mscz")
	edit := describe(fields{"part": "Guitar", "staff": 1, "first_measure": 1, "measures": []string{"F3:w"}})
	if _, err := EditPart(path, edit, out, false); err == nil || !strings.Contains(err.Error(), "linked") {
		t.Errorf("got %v", err)
	}
	mscx := strings.Replace(mscxOf(t, resaved(t, duet("D3:w"))), "</Score>", "<Score><name>Sax</name></Score></Score>", 1)
	parts := filepath.Join(t.TempDir(), "parts.mscx")
	if err := os.WriteFile(parts, []byte(mscx), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := EditPart(parts, editText("Sax", 1, "E3:w"), filepath.Join(t.TempDir(), "o.mscx"), false); err == nil || !strings.Contains(err.Error(), "File > Parts") {
		t.Errorf("got %v", err)
	}
}
