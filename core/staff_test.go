package core

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// made has MuseScore build a score, and opens it.
func made(t *testing.T, description []byte) *scoreFile {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.mscz")
	if err := Create(description, path, false); err != nil {
		t.Fatal(err)
	}
	f, err := openScore(path)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func staffTexts(t *testing.T, f *scoreFile, part string, staff int) (*staffMusic, []string) {
	t.Helper()
	p, err := f.part(part)
	if err != nil {
		t.Fatal(err)
	}
	music, err := f.music(p, staff)
	if err != nil {
		t.Fatal(err)
	}
	s := f.readMusic(p, music)
	var texts []string
	for _, m := range s.measures {
		text := m.text()
		if m.trouble != "" {
			text = "? " + m.trouble
		}
		texts = append(texts, text)
	}
	return s, texts
}

// What musetool wrote reads back as it was, for every kind of notation.
func TestExamplesReadBack(t *testing.T) {
	needsMuseScore(t)
	paths, err := filepath.Glob("../examples/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatal(err)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			score, err := Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			f := made(t, data)
			for i, part := range score.Parts {
				for j, staff := range part.Staves {
					if staff.Tab != nil {
						continue
					}
					_, got := staffTexts(t, f, f.parts()[i].name, j+1)
					var want []string
					for _, voices := range staff.Measures {
						want = append(want, formatMeasure(voices))
					}
					for m := range want {
						if m >= len(got) || plainer(t, got[m], part.Drums) != plainer(t, want[m], part.Drums) {
							t.Errorf("%s staff %d measure %d:\n got %s\nwant %s", part.Name, j+1, m+1, got[min(m, len(got)-1)], want[m])
						}
					}
				}
			}
		})
	}
}

func TestReadBack(t *testing.T) {
	for name, measures := range map[string][]string{
		"tuplets":      {"C3:q/3:2q D3:e/3:2q E3:e/3:2q F3:q/3:2q G3:h", "C3:e/5 D3:e/5 E3:e/5 F3:e/5 G3:e/5 C3:q/3 D3:e/3 C3:e./3 D3:s/3 E3:e/3", "C3:s/7:8 C3:s/7:8 C3:s/7:8 C3:s/7:8 C3:s/7:8 C3:s/7:8 C3:s/7:8 C3:h"},
		"ties, slurs":  {"C3:h (D3:h~", "D3:q E3:q) (F3:q G3:q)", "[C3 E3]:w~", "[C3 E3]:h r:h | C2:w"},
		"hairpins":     {"C3:q{<} D3:q{!} E3:q{>} F3:q", "G3:w{p} | C2:h C2:h", "C3:q{<} D3:q E3:h", "C3:w{!}"},
		"marks":        {"C3:q{stacc,acc,ferm,finger=2,lyric=la la,text=pizz.} D3:q{ten,up} E3:h{fp}", "(D3:e{grace} C3:w)", "D3:s{appog} E3:s{appog} C3:w{clef=tenor}", "C3:h B#2:h{clef=bass}"},
		"accidentals":  {"F#3:q F3:q Fb3:q F##3:q", "Bbb2:q Cb3:q B#2:q E#3:q"},
		"voices, dots": {"C4:q.. D4:s E4:h | R | C3:w", "R", "C3:h. r:q"},
	} {
		t.Run(name, func(t *testing.T) {
			needsMuseScore(t)
			for _, instrument := range []string{"Cello", "Clarinet", "Baritone Saxophone", "Contrabass"} {
				f := made(t, describe(fields{"key": "Eb major", "parts": []any{fields{"name": instrument, "clef": "bass", "measures": measures}}}))
				if s, got := staffTexts(t, f, instrument, 1); !slices.Equal(got, measures) || s.info[0].Key.Fifths != -3 {
					t.Errorf("%s: key %d\n got %q\nwant %q", instrument, s.info[0].Key.Fifths, got, measures)
				}
			}
		})
	}
}

// plainer leaves out what can be written in more than one way: the order of
// articulations, a hairpin's end where a dynamic already ends it, and strings.
func plainer(t *testing.T, text string, drums bool) string {
	t.Helper()
	voices, wrong := parseMeasure(text, drums)
	if wrong != nil {
		t.Fatalf("%s: %v", text, wrong)
	}
	for _, events := range voices {
		for i := range events {
			slices.Sort(events[i].Articulations)
			events[i].HairpinEnd = false
			events[i].StringChoice = nil
		}
	}
	return formatMeasure(voices)
}
