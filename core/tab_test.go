package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func onePart(p fields) []byte { return describe(fields{"parts": []any{p}}) }

func guitar(measures ...string) []byte {
	return onePart(fields{"name": "Guitar", "tab": "linked", "measures": measures})
}

func TestStringChoice(t *testing.T) {
	for _, c := range []struct {
		measure string
		want    [][]int
	}{
		{"E4:q B3:q F4:q E2:q", [][]int{{1}, {2}, {1}, {6}}},
		{"[E2 B2 E3 G3 B3 E4]:w", [][]int{{6, 5, 4, 3, 2, 1}}},
		{"B4:h{string=2} [E3 B3]:h{string=5 4}", [][]int{{2}, {5, 4}}},
		{"E4:h~{string=2} E4:h", [][]int{{2}, {2}}}, // a tied note stays on its string
		{"E4:w | F4:w", [][]int{{1}, {2}}},          // voices don't share one
	} {
		score, err := Parse(guitar(c.measure))
		if err != nil {
			t.Errorf("%s: %v", c.measure, err)
			continue
		}
		var got [][]int
		for _, events := range score.Parts[0].Staves[1].Measures[0] {
			for _, e := range events {
				got = append(got, e.Strings)
			}
		}
		if !slices.EqualFunc(got, c.want, slices.Equal) {
			t.Errorf("%s: got strings %v, want %v", c.measure, got, c.want)
		}
	}
}

func TestBadTab(t *testing.T) {
	expectProblem(t, guitar("C2:w"), "C2 is out of range")
	expectProblem(t, guitar("[E2 F2]:w"), "same string")
	expectProblem(t, guitar("E4:w{string=7}"), "no string 7")
	expectProblem(t, guitar("E2:w{string=1}"), "can't be played on string 1")
	expectProblem(t, guitar("[E3 B3]:w{string=4}"), "one string for each note")
	expectProblem(t, cello(nil, "C3:w{string=1}"), "string= needs 'tab'")
	expectProblem(t, onePart(fields{"name": "Guitar", "tab": "yes", "measures": []string{"R"}}), "'only' or 'linked'")
	expectProblem(t, onePart(fields{"name": "Violin", "tab": "only", "measures": []string{"R"}}), "give a 'tuning'")
	expectProblem(t, onePart(fields{"name": "Guitar", "tuning": []string{"E2"}, "measures": []string{"R"}}), "needs 'tab'")
	expectProblem(t, onePart(fields{"name": "Guitar", "tab": "only", "tuning": []string{"X2"}, "measures": []string{"R"}}), "bad pitch")
	expectProblem(t, onePart(fields{"name": "Guitar", "tab": "only", "measures": []string{"E4:w", "E4:w{clef=bass}"}}), "has no clef changes")
}

func TestBadDrums(t *testing.T) {
	drums := func(measure string) []byte {
		return onePart(fields{"name": "Drums", "measures": []string{measure}})
	}
	expectProblem(t, drums("gong:w"), `unknown drum "gong"`)
	expectProblem(t, drums("C4:w"), "can't read")
	expectProblem(t, drums("kick:w{fig=6}"), "can't have figures")
	expectProblem(t, cello(nil, "kick:w"), "can't read")
	expectProblem(t, onePart(fields{"name": "Drums", "clef": "bass", "measures": []string{"R"}}), "no 'clef'")
}

func TestFigures(t *testing.T) {
	got, err := parseFigures("6 #4-b5/ n")
	want := [][]Figure{{{"", "6", ""}, {"#", "4", ""}}, {{"b", "5", "/"}, {"n", "", ""}}}
	if err != nil || !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("got %v, %v", got, err)
	}
	expectProblem(t, cello(nil, "C3:w{fig=x}"), "bad figure")
	expectProblem(t, cello(nil, "C3:w{fig=6-}"), "empty place")
	expectProblem(t, cello(nil, "C3:w{fig=6/}"), "write 6+")
	expectProblem(t, cello(nil, "r:w{fig=6}"), "a rest can't have figures")
}

func TestBandInMuseScore(t *testing.T) {
	needsMuseScore(t)
	mscx, back := throughMuseScore(t, example(t, "band.json"))

	// Notes on the standard staff, the linked tablature and the bass tablature.
	got, _, _ := readBack(back)
	got = slices.DeleteFunc(got, func(s sound) bool { return s.staff > 2 })
	want := slices.DeleteFunc(described(t, example(t, "band.json")), func(s sound) bool { return s.staff > 2 })
	if !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}

	music := map[string]*element{}
	for _, s := range mscx.child("Score").Kids {
		if s.XMLName.Local == "Staff" {
			music[s.attr("id")] = s
		}
	}
	t.Run("staves are linked", func(t *testing.T) {
		for _, name := range []string{"Chord", "Note", "Rest", "Tuplet", "Tie"} {
			main, tab := music["1"].all(name), music["2"].all(name)
			if len(main) == 0 || len(main) != len(tab) {
				t.Errorf("%d and %d of %s", len(main), len(tab), name)
				continue
			}
			for i := range main {
				if main[i].child("linkedMain") == nil || tab[i].child("linked") == nil {
					t.Errorf("%s %d isn't linked", name, i+1)
				}
			}
		}
	})
	t.Run("strings", func(t *testing.T) {
		open := []int{64, 59, 55, 50, 45, 40}
		for _, n := range music["2"].all("Note") {
			if open[n.number("string")]+n.number("fret") != n.number("pitch") {
				t.Errorf("pitch %d is on string %d, fret %d", n.number("pitch"), n.number("string")+1, n.number("fret"))
			}
		}
	})
	t.Run("drums", func(t *testing.T) {
		var got []int
		for _, n := range music["4"].child("Measure").all("Note") {
			got = append(got, n.number("pitch"))
		}
		slices.Sort(got)
		if want := []int{36, 36, 36, 38, 38, 42, 42, 42, 42, 42, 42, 42, 46}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

func TestEveryDrumReachesMuseScore(t *testing.T) {
	needsMuseScore(t)
	var measures []string
	var want []int
	for _, d := range drums {
		measures = append(measures, d.name+":w")
		want = append(want, d.midi)
	}
	mscx, _ := throughMuseScore(t, onePart(fields{"name": "Drums", "measures": measures}))
	var got []int
	for _, n := range mscx.all("Note") {
		got = append(got, n.number("pitch"))
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestFiguredBassInMuseScore(t *testing.T) {
	needsMuseScore(t)
	mscx, _ := throughMuseScore(t, example(t, "figured-bass.json"))
	var got []string
	for _, f := range mscx.all("FiguredBass") {
		var stack []string
		for _, item := range f.all("FiguredBassItem") {
			figure := item.text("digit")
			if item.child("prefix") != nil {
				figure = "*" + figure
			}
			if item.child("suffix") != nil {
				figure += "*"
			}
			stack = append(stack, figure)
		}
		got = append(got, f.text("ticks")+" "+strings.Join(stack, " "))
	}
	want := []string{"1/2 6", "1/4 6 5", "1/4 6*", "1/4 6 4", "1/4 5 *", "1/1 8 5 *"}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestTabWithoutMuseScore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.musicxml")
	if err := Create(guitar("E4:w"), path, false); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "<sign>TAB</sign>") {
		t.Error("no tablature")
	}
}

// MuseScore chooses strings of its own when it reads MusicXML, so the choices
// have to be put into the finished score.
func TestCreateOnChosenStrings(t *testing.T) {
	needsMuseScore(t)
	want := []string{"B3:q{string=3} [E3 B3]:q{string=5 4} (E3:h~{string=6}", "E3:h B3:h{string=4})"}
	path := filepath.Join(t.TempDir(), "guitar.mscz")
	for _, tab := range []string{"linked", "only"} {
		if err := Create(onePart(fields{"name": "Guitar", "tab": tab, "measures": want}), path, true); err != nil {
			t.Fatal(err)
		}
		read, err := ReadPart(path, "Guitar", 1, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		// The tie keeps the second E on its string without a word.
		for i, m := range read.Measures {
			if m == nil || *m != want[i] {
				t.Errorf("%s: measure %d is %s, want %s", tab, i+1, mustJSON(t, m), want[i])
			}
		}
	}
}
