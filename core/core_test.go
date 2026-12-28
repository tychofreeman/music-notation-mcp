package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fields = map[string]any

// cello describes a one-staff score, with any extra fields for the top level.
func cello(extra fields, measures ...string) []byte {
	score := fields{"parts": []any{fields{"name": "Cello", "clef": "bass", "measures": measures}}}
	for k, v := range extra {
		score[k] = v
	}
	return describe(score)
}

func describe(score fields) []byte {
	data, err := json.Marshal(score)
	if err != nil {
		panic(err)
	}
	return data
}

func problemsIn(t *testing.T, description []byte) []string {
	t.Helper()
	_, err := Parse(description)
	if err == nil {
		t.Fatalf("no problem found in %s", description)
	}
	return err.(*ScoreError).Problems
}

func expectProblem(t *testing.T, description []byte, want string) {
	t.Helper()
	found := problemsIn(t, description)
	if !slices.ContainsFunc(found, func(p string) bool { return strings.Contains(p, want) }) {
		t.Errorf("want a problem with %q, got:\n%s", want, strings.Join(found, "\n"))
	}
}

func TestReportsAllProblemsAtOnce(t *testing.T) {
	found := problemsIn(t, cello(nil, "C3:q", "C3:w", "H3:w", "C3:w C3:q"))
	want := []string{
		"part 1 (Cello), measure 1: has 1 quarter-note beats, needs 4 (3 short)",
		`part 1 (Cello), measure 3: can't read "H3:w"`,
		"part 1 (Cello), measure 4: has 5 quarter-note beats, needs 4 (1 over)",
	}
	if !slices.Equal(found, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(found, "\n"), strings.Join(want, "\n"))
	}
}

func TestBadNotation(t *testing.T) {
	for _, c := range []struct {
		want     string
		measures []string
	}{
		{"never closed", []string{"(C3:w"}},
		{"never opened", []string{"C3:w)"}},
		{"same pitch", []string{"C3:w~", "D3:w"}},
		{"leading nowhere", []string{"C3:w~"}},
		{"leads into a rest", []string{"C3:w~", "R"}},
		{"beats", []string{"C3:e/3 D3:e/3 E3:h."}},
		{"tuplet group is incomplete (3 in the time of 2)", []string{"C3:e/3 D3:q E3:h F3:e/3 G3:e/3"}},
		{"unknown marking", []string{"C3:w{loud}"}},
		{"voice 2: has 2 quarter-note beats", []string{"C3:w | C3:h"}},
		{"voice 2: can't read", []string{"C3:w | H3:w"}},
		{"voice 2: is empty", []string{"C3:w |"}},
		{"at most 4", []string{"C3:w | C3:w | C3:w | C3:w | C3:w"}},
		{"voice 2: the tie from measure 1 continues", []string{"C3:w | E3:w~", "C3:w"}},
		{"never closed", []string{"C3:w{<}"}},
		{"never opened", []string{"C3:w{!}"}},
		{"before a note in the same measure", []string{"C3:w D3:e{grace}"}},
		{"not a rest", []string{"D3:e{grace} r:w"}},
		{"only articulations", []string{"D3:e{grace,mf} C3:w"}},
		{"unknown clef", []string{"C3:w{clef=soprano}"}},
		{"opening clef", []string{"C3:w{clef=tenor}"}},
		{"first voice", []string{"C3:w", "C3:w | E3:w{clef=tenor}"}},
		{"tuplet group is incomplete (5 in", []string{"C3:e/5 D3:e/5 E3:e/5 F3:e/5 G3:s/5 A3:h"}},
		{"tuplet group is incomplete (3 in", []string{"C3:e/3:2q D3:e/3:2q E3:e/3:2q C3:h."}},
		{"bad tuplet", []string{"C3:e/1"}},
		{"bad tuplet", []string{"C3:e/4:4"}},
		{"bad tuplet", []string{"C3:e/16"}},
		{"can't read tuplet", []string{"C3:e/5e"}},
	} {
		t.Run(strings.Join(c.measures, " / "), func(t *testing.T) {
			expectProblem(t, cello(nil, c.measures...), c.want)
		})
	}
}

func TestBadStructure(t *testing.T) {
	part := func(p fields) []byte { return describe(fields{"parts": []any{p}}) }
	expectProblem(t, part(fields{"name": "Cello", "clef": "x", "measures": []string{"R"}}), "unknown clef")
	expectProblem(t, part(fields{"name": "Zorp", "measures": []string{"R"}}), "unknown instrument")
	expectProblem(t, part(fields{"name": "Cello"}), "either 'measures' or 'staves'")
	expectProblem(t, part(fields{"name": "Cello", "measures": []any{1}}), "must be a string")
	expectProblem(t, describe(fields{"parts": []any{
		fields{"name": "Cello", "measures": []string{"R"}},
		fields{"name": "Violin", "measures": []string{"R", "R"}},
	}}), "different numbers")
	expectProblem(t, cello(fields{"tittle": "x"}, "R"), "unknown field")
	expectProblem(t, cello(fields{"title": 5}, "R"), "title must be a string")
	expectProblem(t, cello(fields{"time": "4/5"}, "R"), "bad time")
	expectProblem(t, cello(fields{"key": "H major"}, "R"), "bad key")
	expectProblem(t, cello(fields{"tempo": 0}, "R"), "tempo must be a positive number")
	expectProblem(t, cello(fields{"pickup": -1}, "R"), "pickup must be a positive number")
	expectProblem(t, cello(fields{"pickup": 0.3333}, "R"), "isn't a length that notes can fill")
	expectProblem(t, cello(fields{"changes": []any{fields{"measure": 2}}}, "R"), "between 1 and 1")
	expectProblem(t, []byte(`{"parts": [}`), "valid JSON")
	expectProblem(t, []byte(`[]`), "must be a JSON object")
}

func TestBadEndings(t *testing.T) {
	for _, c := range []struct{ want, endings string }{
		{"repeat_end", `[{"number": 1, "from": 2}]`},
		{"in order", `[{"number": 1, "from": 2}, {"number": 3, "from": 3}]`},
		{"overlap", `[{"number": 1, "from": 1, "to": 2}, {"number": 2, "from": 2}]`},
		{"between 1 and 3", `[{"number": 1, "from": 2, "to": 9}]`},
		{"positive number", `[{"number": "1", "from": 2}]`},
	} {
		expectProblem(t, cello(fields{"endings": json.RawMessage(c.endings)}, "R", "R", "R"), c.want)
	}
}

func TestNewDynamicOrHairpinEndsTheOpenOne(t *testing.T) {
	if _, err := Parse(cello(nil, "C3:q{p,<} D3:q{f,>} E3:q{<} F3:q{ff}")); err != nil {
		t.Error(err)
	}
}

func TestPickupCanBeAFraction(t *testing.T) {
	if _, err := Parse(cello(fields{"pickup": "1/3"}, "R", "C3:w")); err != nil {
		t.Error(err)
	}
}

func TestFindInstrument(t *testing.T) {
	for _, c := range []struct {
		name, abbreviation string
		transpose          Interval
	}{
		{"Violoncello", "Vc", Interval{}},
		{"Violin 2", "Vln", Interval{}},
		{"violon", "Vln", Interval{}},
		{"Clarinet", "Cl", Interval{-1, -2}},
		{"Clarinet in A", "Cl", Interval{-2, -3}},
		{"E-flat Clarinet", "Cl", Interval{2, 3}},
		{"Bass Clarinet in Bb", "Bs Cl", Interval{-8, -14}},
		{"Horn in F", "Hn", Interval{-4, -7}},
		{"Alto Sax", "A Sax", Interval{-5, -9}},
		{"Contrabass", "Cb", Interval{-7, -12}},
	} {
		got := FindInstrument(c.name)
		if got == nil || got.Name != c.name || got.Abbreviation != c.abbreviation || got.Transpose != c.transpose {
			t.Errorf("%s: got %+v", c.name, got)
		}
	}
	if got := FindInstrument("Zorp"); got != nil {
		t.Errorf("Zorp: got %+v", got)
	}
}

// A clarinet part in F# major would need 8 sharps, so it is written in A-flat.
func TestTransposedKeysStayReadable(t *testing.T) {
	b := Interval{-1, -2}
	if got := writtenKey(6, b); got != -4 {
		t.Errorf("key has %d fifths, want -4", got)
	}
	aSharp := Pitch{Step: 5, Alter: 1, Octave: 4}
	if got := writtenPitch(aSharp, b, 6); got != (Pitch{Step: 0, Alter: 0, Octave: 5}) {
		t.Errorf("A#4 is written %+v, want C5", got)
	}
}

func TestTupletBrackets(t *testing.T) {
	for measure, want := range map[string]string{
		"C3:e/3 C3:e/3 C3:e/3 C3:e/3 C3:e/3 C3:e/3":               "[-][-]",
		"C3:q/3 C3:e/3 C3:e/3 C3:q/3":                             "[][]",
		"C3:s/3 C3:s/3 C3:e/3 C3:e/3":                             "[--]",
		"C3:e/3 r:e/3 C3:e{grace} C3:e/3 C3:q":                    "[--]-",
		"C3:e./3 C3:s/3 C3:e/3":                                   "[-]",
		"C3:q/3:2q C3:e/3:2q C3:e/3:2q C3:q/3:2q":                 "[--]",
		"C3:e/3 C3:e/3 C3:e/3 C3:e/5 C3:e/5 C3:e/5 C3:e/5 C3:e/5": "[-][---]",
		"C3:e/6 C3:e/6 C3:e/6 C3:e/6 C3:e/6 C3:e/6":               "[----]",
		"C3:e/6 C3:e/6 C3:s/6 C3:s/6 C3:e/6 C3:e/6 C3:e/6":        "[-----]",
		"C3:e/2 C3:e/2 C3:e/2 C3:e/2":                             "[][]",
	} {
		events, err := parseVoice(measure, false)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, n := range (&voicePlan{}).measure(events, 0) {
			got += map[string]string{"start": "[", "stop": "]", "": "-"}[n.tuplet]
		}
		if got != want {
			t.Errorf("%s: got %s, want %s", measure, got, want)
		}
	}
}

func TestAccidentalsArePrintedOnceAcrossVoices(t *testing.T) {
	score, err := Parse(cello(fields{"key": "G major"}, "F#3:h F3:h | r:q F#3:q F3:q F#3:q~", "r:q F#3:h. | F#3:h F#3:h"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, voices := range planStaff(score.Parts[0].Staves[0], score.Measures, Interval{}) {
		for _, notes := range voices {
			for _, n := range notes {
				for _, p := range n.written {
					name := ""
					if p.accidental != nil {
						name = accidentalNames[*p.accidental]
					}
					got = append(got, name)
				}
			}
		}
	}
	want := []string{"", "natural", "", "", "sharp", "", "", ""}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestWontOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.musicxml")
	if err := Create(cello(nil, "C3:w"), path, false); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	err := Create(cello(nil, "D3:w"), path, false)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("got error %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the file changed")
	}
	if err := Create(cello(nil, "D3:w"), path, true); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(path); string(after) == string(before) {
		t.Error("force didn't replace the file")
	}
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 1 {
		t.Errorf("left %d files behind", len(files)-1)
	}
}
