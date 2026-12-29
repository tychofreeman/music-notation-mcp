package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// checkCopies makes sure that tablature and separate parts show the same notes
// as the staves they go with, and that MuseScore would find the two linked.
func checkCopies(t *testing.T, path string) {
	t.Helper()
	f, err := openScore(path)
	if err != nil {
		t.Fatal(err)
	}
	if f, err = f.withoutMultiRests(); err != nil {
		t.Fatal(err)
	}
	if f, err = f.nameLinks(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(f.mscx), "<linked>") {
		t.Error("some links lead nowhere")
	}
	for _, p := range f.parts() {
		for i := range p.staves {
			copies, err := f.copies(p, i+1)
			if err != nil {
				t.Fatal(err)
			}
			want, wantLinks := notesOf(t, copies[0])
			for _, c := range copies[1:] {
				got, links := notesOf(t, c)
				if !slices.Equal(got, want) {
					t.Errorf("%s, staff %d, in part %d:\n got %q\nwant %q", p.name, i+1, c.score, got, want)
				}
				if !slices.Equal(links, wantLinks) {
					t.Errorf("%s, staff %d, in part %d: the wrong notes are linked:\n got %v\nwant %v", p.name, i+1, c.score, links, wantLinks)
				}
			}
		}
	}
}

// notesOf returns a copy's measures without markings, and the numbers of the
// links on its notes, chords, rests and ties.
func notesOf(t *testing.T, c *staffCopy) (texts, links []string) {
	for _, m := range c.old.measures {
		texts = append(texts, m.notes())
	}
	c.old.elements(func(n *node, measure, voice int, time Ticks) {
		if slices.Contains([]string{"Chord", "Note", "Rest", "Tuplet", "Tie"}, n.name) {
			id := n.value("lid")
			if id == "" {
				t.Errorf("%s in measure %d, part %d isn't linked", n.name, measure+1, c.score)
			}
			links = append(links, n.name+id)
		}
	})
	return texts, links
}

func TestEditPartsAndTablature(t *testing.T) {
	needsMuseScore(t)
	checkCopies(t, partsFile)
	for name, c := range map[string]struct {
		part     string
		staff    int
		first    int
		measures []any
	}{
		"a transposing part":     {"Sax", 1, 1, []any{"A4:q{acc,f} (G4:e B4:e) C5:h~", "C5:h D5:h{<}", "E5:h (D5:e/3 C5:e/3 B4:e/3) G4:q{lyric=oh}"}},
		"notes in a rest":        {"Sax", 1, 10, []any{"E4:q{p,>} D4:q E4:q{!}"}},
		"rests for notes":        {"Sax", 1, 1, []any{"R", "R"}},
		"one staff of a piano":   {"Piano", 2, 5, []any{"C3:q E3:q D3:h{clef=treble}", "[G3 B3]:h{clef=bass} G3:h", "G2:h. r:q | r:h C3:h"}},
		"linked tablature":       {"Guitar", 1, 1, []any{"E3:q{acc,mf} A3:e C4:e B3:h~", "B3:q (D4:q [E3 B3]:h{text=let ring})", "E3:q{f} G3:e{grace} A3:q B3:q r:q"}},
		"strings chosen":         {"Guitar", 1, 4, []any{"[E3 G3]:h{string=5 4} B3:h{string=3}"}},
		"only tablature":         {"Bass", 1, 1, []any{"E2:q{f} G2:q{string=4} A2:h~", "A2:h D2:h{acc}"}},
		"drums":                  {"Drums", 1, 2, []any{"hihat:e hihat:e snare:q crash:h | kick:h kick:h"}},
		"a tie into a new space": {"Bass", 1, 4, []any{"E2:h A2:h"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			edit := fields{"part": c.part, "staff": c.staff, "first_measure": c.first, "measures": c.measures}
			before, err := ReadPart(partsFile, c.part, c.staff, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, again := edited(t, partsFile, []byte(mustJSON(t, edit)))
			checkCopies(t, again)
			read, err := ReadPart(again, c.part, c.staff, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			for i, m := range read.Measures {
				want := *before.Measures[i]
				if j := i + 1 - c.first; j >= 0 && j < len(c.measures) {
					want = c.measures[j].(string)
				}
				if m == nil || *m != want {
					t.Errorf("measure %d: got %s, want %s", i+1, mustJSON(t, m), want)
				}
			}
		})
	}
}

// Undoing an edit gives the file that was there before.
func TestEditPartsBackAndForth(t *testing.T) {
	needsMuseScore(t)
	dir := t.TempDir()
	same, there, back := filepath.Join(dir, "same.mscz"), filepath.Join(dir, "there.mscz"), filepath.Join(dir, "back.mscz")
	if _, err := Convert(partsFile, same, false); err != nil {
		t.Fatal(err)
	}
	read, err := ReadPart(partsFile, "Guitar", 1, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EditPart(same, []byte(`{"part": "Guitar", "staff": 1, "first_measure": 1, "measures": ["C4:w", "D4:h E4:h"]}`), there, false); err != nil {
		t.Fatal(err)
	}
	if _, err := EditPart(there, []byte(mustJSON(t, read)), back, false); err != nil {
		t.Fatal(err)
	}
	final := filepath.Join(dir, "final.mscz")
	if _, err := Convert(back, final, false); err != nil {
		t.Fatal(err)
	}
	want, got := strings.Split(mscxOf(t, same), "\n"), strings.Split(mscxOf(t, final), "\n")
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("line %d differs:\n got %s\nwant %s", i+1, strings.Join(got[max(0, i-4):min(len(got), i+5)], "\n"), strings.Join(want[max(0, i-4):min(len(want), i+5)], "\n"))
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	text, err := JSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// Tablature gets the kinds of marking it has already, and no others.
func TestEditTablatureWithMarkings(t *testing.T) {
	needsMuseScore(t)
	dir := t.TempDir()
	made, marked := filepath.Join(dir, "made.mscz"), filepath.Join(dir, "marked.mscx")
	if err := Create(onePart(fields{"name": "Guitar", "tab": "linked", "measures": []string{"E3:q{stacc} G3:q B3:h", "E3:w{p}"}}), made, false); err != nil {
		t.Fatal(err)
	}
	text := mscxOf(t, made)
	tab := strings.LastIndex(text, "<Staff id=")
	chord := tab + strings.Index(text[tab:], "<Note>")
	text = text[:chord] + "<Articulation><subtype>articStaccatoAbove</subtype></Articulation>" + text[chord:]
	if err := os.WriteFile(marked, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.mscx")
	if _, err := EditPart(marked, []byte(`{"part": "Guitar", "staff": 1, "first_measure": 1, "measures": ["(E3:q{acc,f} G3:q) B3:h", "D3:w{ten}"]}`), out, false); err != nil {
		t.Fatal(err)
	}
	checkCopies(t, out)
	for staff, want := range [][]string{{"(E3:q{acc,f} G3:q) B3:h", "D3:w{ten}"}, {"E3:q{acc} G3:q B3:h", "D3:w{ten}"}} {
		read, err := ReadPart(out, "Guitar", staff+1, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		for i, m := range read.Measures {
			if m == nil || *m != want[i] {
				t.Errorf("staff %d measure %d is %s, want %s", staff+1, i+1, mustJSON(t, m), want[i])
			}
		}
	}
}
