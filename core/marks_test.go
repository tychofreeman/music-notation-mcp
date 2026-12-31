package core

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// chordsOf reads the chord symbols of a staff, with "?" for a measure that has
// one the notation can't write.
func chordsOf(t *testing.T, path, part string, staff int) []string {
	t.Helper()
	read, err := ReadPart(path, part, staff, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, c := range read.Chords {
		if c == nil {
			texts = append(texts, "?")
		} else {
			texts = append(texts, *c)
		}
	}
	return texts
}

func settingsOf(t *testing.T, path string) []Setting {
	t.Helper()
	o, err := Describe(path)
	if err != nil {
		t.Fatal(err)
	}
	return o.Changes
}

func TestBadChords(t *testing.T) {
	for _, c := range []struct{ want, chords string }{
		{`can't read chord "H7"`, "H7"},
		{`can't read chord "Gfoo"`, "Gfoo"},
		{`can't read chord "G:x"`, "G:x"},
		{"has 2 quarter-note beats, needs 4", "G:h"},
		{"has 6 quarter-note beats, needs 4", "G:w D7:h"},
		{"say how long G lasts", "G D7"},
		{"no time left for D7", "G:w D7"},
	} {
		part := fields{"name": "Cello", "measures": []string{"R", "R"}, "chords": []any{nil, c.chords}}
		found := problemsIn(t, onePart(part))
		if len(found) != 1 || !strings.HasPrefix(found[0], "part 1 (Cello), chords, measure 2: ") || !strings.Contains(found[0], c.want) {
			t.Errorf("%s: got %q", c.chords, found)
		}
	}
	expectProblem(t, onePart(fields{"name": "Cello", "measures": []string{"R"}, "chords": []string{"G", "G"}}), "chords, measure 2: the score has only 1")
	expectProblem(t, onePart(fields{"name": "Cello", "measures": []string{"R"}, "chords": []any{1}}), "must be a string")
	expectProblem(t, onePart(fields{"name": "Piano", "staves": []any{fields{"measures": []string{"R"}}}, "chords": []string{"G"}}), "'chords'")
}

// What a description says about chords, breaks and tempo is what reading gives
// from the file that MuseScore makes of it.
func TestCreateWithMarks(t *testing.T) {
	needsMuseScore(t)
	path := filepath.Join(t.TempDir(), "made.mscz")
	chords := []string{"G", "Am7:h D7", "r:q G#dim7", "A7b9:q. Dsus4", "Bb:h r:e F6/9", "N.C.", "", "F#m7b5:q B7(b9):q Ebmaj7#11:q C/E"}
	rests := slices.Repeat([]string{"R"}, len(chords))
	notes := slices.Repeat([]string{"C4:q D4:h."}, len(chords))
	if err := Create(describe(fields{"key": "G major", "tempo": 72, "tempo_text": "Andante", "parts": []any{
		fields{"name": "Clarinet", "measures": notes, "chords": chords},
		fields{"name": "Piano", "staves": []any{fields{"measures": rests}, fields{"measures": rests, "chords": chords}}},
		fields{"name": "Guitar", "tab": "linked", "measures": rests, "chords": chords}},
		"changes": []any{fields{"measure": 3, "line_break": true}, fields{"measure": 4, "tempo_text": "Calmo & <slow>"},
			fields{"measure": 5, "tempo": 92.5, "line_break": true}}}), path, false); err != nil {
		t.Fatal(err)
	}
	for part, staff := range map[string]int{"Clarinet": 1, "Piano": 2, "Guitar": 1} {
		if got := chordsOf(t, path, part, staff); !slices.Equal(got, chords) {
			t.Errorf("%s:\n got %q\nwant %q", part, got, chords)
		}
	}
	if got := chordsOf(t, path, "Piano", 1); got != nil {
		t.Errorf("the other staff got chords: %q", got)
	}
	if !strings.Contains(flat(t, path), "<Harmony><root>17</root></Harmony>") { // A for a sounding G
		t.Error("the clarinet's chords aren't transposed")
	}
	want := []Setting{{Measure: 1, Key: "G major", Time: "4/4", Tempo: 72, TempoText: "Andante"}, {Measure: 3, LineBreak: true},
		{Measure: 4, TempoText: "Calmo & <slow>"}, {Measure: 5, Tempo: 92.5, LineBreak: true}}
	if got := settingsOf(t, path); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestEditChords(t *testing.T) {
	needsMuseScore(t)
	before := mscxOf(t, partsFile)
	edit := func(part string, first int, chords ...any) []byte {
		return describe(fields{"part": part, "staff": 1, "first_measure": first, "chords": chords})
	}
	// Measure 2 starts with a half note, and measure 3 is a rest.
	result, path := edited(t, partsFile, edit("Sax", 1, "G", "Am7:q D7", "r:q G#dim7:h A7b9", nil, "Bb/D"))
	want := []string{"G", "Am7:q D7", "r:q G#dim7:h A7b9", "", "Bb/D", "", "", "", "", "", "", ""}
	if got := chordsOf(t, path, "Sax", 1); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := result.Summary(); !strings.Contains(got, "Changed the chord symbols of Sax in measures 1, 2, 3, 5.") {
		t.Errorf("summary: %s", got)
	}
	checkCopies(t, path)
	after := mscxOf(t, path)
	if got := strings.Count(after, "<Harmony>"); got != 12 { // six, also in the separate part
		t.Errorf("%d chord symbols, want 12", got)
	}
	if got, want := strings.Count(after, "<Note>"), strings.Count(before, "<Note>"); got != want {
		t.Errorf("%d notes, want %d", got, want)
	}
	first := flat(t, path)
	first = first[strings.Index(first, "<Harmony>"):]
	first = first[:strings.Index(first, "</Harmony>")]
	if !strings.Contains(first, "<linkedMain/>") || !strings.Contains(first, "<root>18</root>") { // E for a sounding G
		t.Errorf("not linked, or not transposed for the saxophone: %s", first)
	}

	// Other notes keep the chord symbols, and other chords the notes.
	_, path = edited(t, path, editText("Sax", 2, "C5:w{<}", "A4:e B4:e C5:h."))
	if got := chordsOf(t, path, "Sax", 1); !slices.Equal(got, want) {
		t.Errorf("after new notes: got %q", got)
	}
	_, path = edited(t, path, edit("Sax", 1, "", "Am7:q D7:q. G", nil, "C"))
	want[0], want[1], want[3] = "", "Am7:q D7:q. G", "C"
	if got := chordsOf(t, path, "Sax", 1); !slices.Equal(got, want) {
		t.Errorf("after new chords: got %q", got)
	}
	if got := textsOf(t, path, "Sax")[1]; got != "C5:w{<}" {
		t.Errorf("the notes became %q", got)
	}
	checkCopies(t, path)

	// Reading gives what editing takes.
	read, err := ReadPart(path, "Sax", 1, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	result, _ = edited(t, path, []byte(mustJSON(t, read)))
	if got := result.Summary(); !strings.Contains(got, "nothing changed") {
		t.Errorf("sending back what was read: %s", got)
	}

	// Tablature doesn't repeat the chord symbols of its standard staff.
	_, path = edited(t, partsFile, edit("Guitar", 1, "Em"))
	if got := strings.Count(mscxOf(t, path), "<Harmony>"); got != 2 {
		t.Errorf("%d chord symbols, want 2", got)
	}
}

// A chord symbol that the notation can't write stays, and reading mentions it.
func TestUnreadableChords(t *testing.T) {
	needsMuseScore(t)
	path := resaved(t, cello(nil, "C3:w", "D3:w"), "<Chord>", "<Harmony><root>14</root><name>what ever</name></Harmony><Chord>")
	read, err := ReadPart(path, "", 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Chords) != 2 || read.Chords[0] != nil || !slices.Contains(read.NotShown, "measure 1: chord symbol") {
		t.Errorf("got %s", mustJSON(t, read))
	}
	_, path = edited(t, path, []byte(`{"first_measure": 1, "chords": [null, "G"]}`))
	if got := chordsOf(t, path, "", 0); !slices.Equal(got, []string{"?", "G"}) {
		t.Errorf("got %q", got)
	}
}

func TestEditTempoAndLineBreaks(t *testing.T) {
	needsMuseScore(t)
	changes := func(changes ...any) []byte { return describe(fields{"changes": changes}) }
	expect := func(path string, want ...Setting) {
		t.Helper()
		var got []Setting
		for _, s := range settingsOf(t, path) {
			if s.Key, s.Time, s.Rehearsal = "", "", ""; s != (Setting{Measure: s.Measure}) {
				got = append(got, s)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}
	}
	expect(partsFile, Setting{Measure: 1, Tempo: 100}, Setting{Measure: 9, Tempo: 80})
	result, path := edited(t, partsFile, changes(
		fields{"measure": 1, "tempo": 72, "tempo_text": "Andante"}, fields{"measure": 4, "tempo": 90, "line_break": true},
		fields{"measure": 7, "tempo_text": "Singer's pace", "line_break": true}, fields{"measure": 9, "tempo": 0}))
	expect(path, Setting{Measure: 1, Tempo: 72, TempoText: "Andante"}, Setting{Measure: 4, Tempo: 90, LineBreak: true},
		Setting{Measure: 7, TempoText: "Singer's pace", LineBreak: true})
	if got := result.Summary(); !strings.Contains(got, "Changed the tempo in measures 1, 4, 7, 9.") || !strings.Contains(got, "Changed the line breaks in measures 4, 7.") {
		t.Errorf("summary: %s", got)
	}
	checkCopies(t, path)
	after := mscxOf(t, path)
	if got := strings.Count(after, "<Tempo>"); got != 3*6 { // in the score and its five separate parts
		t.Errorf("%d tempos, want 18", got)
	}
	if got := strings.Count(after, "<LayoutBreak>"); got != 2 { // separate parts have a layout of their own
		t.Errorf("%d line breaks, want 2", got)
	}

	// What stands there already is no change.
	result, _ = edited(t, path, changes(fields{"measure": 1, "tempo": 72}, fields{"measure": 4, "line_break": true}, fields{"measure": 7, "tempo_text": "Singer's pace"}))
	if got := result.Summary(); !strings.Contains(got, "nothing changed") {
		t.Errorf("summary: %s", got)
	}
	_, path = edited(t, path, changes(fields{"measure": 1, "tempo_text": ""}, fields{"measure": 4, "line_break": false}, fields{"measure": 7, "tempo_text": "", "tempo": 60}))
	expect(path, Setting{Measure: 1, Tempo: 72}, Setting{Measure: 4, Tempo: 90}, Setting{Measure: 7, Tempo: 60, LineBreak: true})
	checkCopies(t, path)
}

// One edit can change everything, or say everything that is wrong.
func TestEditAllAtOnce(t *testing.T) {
	needsMuseScore(t)
	path := resaved(t, duet("D3:w", "E3:w"))
	result, again := edited(t, path, []byte(`{"part": "Sax", "first_measure": 2, "measures": ["F#3:w"], "chords": ["D"],
		"changes": [{"measure": 1, "tempo": 60, "line_break": true}]}`))
	if got := textsOf(t, again, "Sax"); got[1] != "F#3:w" {
		t.Errorf("got %q", got)
	}
	if got := chordsOf(t, again, "Sax", 0); !slices.Equal(got, []string{"", "D"}) {
		t.Errorf("got %q", got)
	}
	for _, want := range []string{"Changed Sax in measure 2.", "chord symbols of Sax in measure 2.", "tempo in measure 1.", "line breaks in measure 1."} {
		if !strings.Contains(result.Summary(), want) {
			t.Errorf("%q isn't in: %s", want, result.Summary())
		}
	}

	out := filepath.Join(t.TempDir(), "out.mscz")
	_, err := EditPart(path, []byte(`{"part": "Sax", "first_measure": 1, "measures": ["D3:h"], "chords": ["H", "G:h", "G"],
		"changes": [{"measure": 3, "tempo": 60}, {"measure": 1, "tempo": -1, "key": "G major"}, {"measure": 2, "line_break": 1}]}`), out, false)
	if err == nil || exists(out) {
		t.Fatal("it was accepted")
	}
	for _, want := range []string{"measure 1: has 2 quarter-note beats", "chords, measure 1: can't read", "chords, measure 2: has 2",
		"chords, measure 3: the score has only 2", "between 1 and 2", "tempo must be", `unknown field "key"`, "line_break"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q isn't in: %v", want, err)
		}
	}
}

// Words without a number go on at the tempo before them, also when that
// changes.
func TestWordsFollowTheTempo(t *testing.T) {
	needsMuseScore(t)
	path := resaved(t, cello(fields{"tempo": 100, "changes": []any{fields{"measure": 2, "tempo_text": "dolce"}, fields{"measure": 3, "tempo": 80}}}, "R", "R", "R", "R"))
	_, path = edited(t, path, []byte(`{"changes": [{"measure": 4, "tempo_text": "calmo"}, {"measure": 3, "tempo": 60}, {"measure": 1, "tempo": 90}]}`))
	var got []string
	for _, part := range strings.Split(flat(t, path), "<tempo>")[1:] {
		got = append(got, part[:strings.Index(part, "<")])
	}
	if want := []string{"1.5", "1.5", "1", "1"}; !slices.Equal(got, want) {
		t.Errorf("got %q beats a second, want %q", got, want)
	}
}

// MuseScore writes the note of a tempo in several ways, such as this one after
// someone typed another number.
func TestReadTempo(t *testing.T) {
	for text, want := range map[string]tempoMark{
		"<b></b><font face=\"ScoreText\"/>\uECA5<b><font face=\"Edwin\"/> = 160</b>": {bpm: 160, shown: true},
		"<sym>metNoteQuarterUp</sym><sym>metAugmentationDot</sym> = 160":             {bpm: 160, shown: true},
		"<b>Presto </b>(<sym>metNoteHalfUp</sym> = 80)":                              {bpm: 160, shown: true, words: "Presto"},
		"<b>Fast &amp; loud</b>": {bpm: 160, words: "Fast & loud"},
	} {
		src := "<Tempo><tempo>2.6666666666666665</tempo><text>" + text + "</text></Tempo>"
		root, err := parseNodes([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		n := root
		if n.name != "Tempo" {
			n = root.child("Tempo")
		}
		got := readTempo(&staffMusic{file: &scoreFile{mscx: []byte(src)}}, n)
		if got.bpm != want.bpm || got.shown != want.shown || got.words != want.words {
			t.Errorf("%s: got %v, %v, %q", text, got.bpm, got.shown, got.words)
		}
	}
}

// MuseScore 3.6 puts a tempo or rehearsal mark below the staff unless the
// MusicXML places it.
func TestMarksGoAboveTheStaff(t *testing.T) {
	description := cello(fields{"tempo": 72, "tempo_text": "Andante", "changes": []any{
		fields{"measure": 2, "rehearsal": "A", "tempo_text": "Calmo"}, fields{"measure": 3, "tempo": 90, "rehearsal": "B"}}},
		"C3:w", "C3:w", "C3:w")
	score, err := Parse(description)
	if err != nil {
		t.Fatal(err)
	}
	xml := string(score.MusicXML())
	if all, above := strings.Count(xml, "<direction>"), strings.Count(xml, `<direction placement="above">`); all != 0 || above != 5 {
		t.Errorf("%d marks above the staff and %d not placed, want 5 and 0:\n%s", above, all, xml)
	}

	needsMuseScore(t)
	path := filepath.Join(t.TempDir(), "made.mscz")
	if err := Create(description, path, false); err != nil {
		t.Fatal(err)
	}
	mscx := mscxOf(t, path)
	if tempos, letters := strings.Count(mscx, "<Tempo>"), strings.Count(mscx, "<RehearsalMark>"); tempos != 3 || letters != 2 {
		t.Errorf("%d tempo and %d rehearsal marks, want 3 and 2", tempos, letters)
	}
	if strings.Contains(mscx, "<placement>below</placement>") {
		t.Errorf("a mark is below the staff:\n%s", mscx)
	}
}
