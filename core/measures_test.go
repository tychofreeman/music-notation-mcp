package core

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// allNotes reads every staff of the main score without markings or ties.
func allNotes(t *testing.T, path string) map[string][]string {
	t.Helper()
	f, err := openScore(path)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	for _, p := range f.parts() {
		for i := range p.staves {
			s, err := f.readMusic(p, i+1)
			if err != nil {
				t.Fatal(err)
			}
			name := fmt.Sprintf("%s %d", p.name, i+1)
			for _, m := range s.measures {
				found[name] = append(found[name], strings.ReplaceAll(m.notes(), "~", ""))
			}
		}
	}
	return found
}

// flat is a score's .mscx without the space between elements.
func flat(t *testing.T, path string) string {
	t.Helper()
	var b strings.Builder
	for _, line := range strings.Split(mscxOf(t, path), "\n") {
		b.WriteString(strings.TrimSpace(line))
	}
	return b.String()
}

// staffOf returns a staff of the main score out of what flat gives, by its id,
// a measure at a time. What comes before the first measure is left out.
func staffOf(flat string, id int) []string {
	_, text, _ := strings.Cut(flat, "</Part><Staff ")
	_, text, _ = strings.Cut("<Staff "+text, fmt.Sprintf(`<Staff id="%d">`, id))
	text, _, _ = strings.Cut(text, "</Staff>")
	return strings.Split(text, "<Measure")[1:]
}

func resave(t *testing.T, path string) string {
	t.Helper()
	again := filepath.Join(t.TempDir(), "again.mscz")
	if _, err := Convert(path, again, false); err != nil {
		t.Fatal(err)
	}
	return again
}

func TestAddMeasures(t *testing.T) {
	needsMuseScore(t)
	before := allNotes(t, partsFile)
	for name, c := range map[string]struct {
		after, count int
		lost         []string
		check        func(t *testing.T, sax, piano, bass []string)
	}{
		"inside a hairpin": {3, 2, nil, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[1], `<Spanner type="HairPin"><HairPin><subtype>0</subtype><linkedMain/></HairPin><next><location><measures>6</measures><fractions>-1/2</fractions>`)
			has(t, sax[7], `<Spanner type="HairPin"><prev><location><measures>-6</measures><fractions>1/2</fractions>`)
			has(t, sax[2], "<startRepeat/>", "<RehearsalMark>")
		}},
		"across a tie, before an ending": {4, 1, []string{"Bass: the tie from measure 4 to 5"}, func(t *testing.T, sax, piano, bass []string) {
			hasNot(t, bass[3]+bass[5], "Tie")
			hasNot(t, sax[4], "Volta")
			has(t, sax[5], "<beginText>1</beginText>")
		}},
		"inside an ending and a slur": {5, 1, nil, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[4], "</Volta><next><location><measures>3</measures></location>")
			has(t, piano[4], "</Slur><next><location><measures>2</measures>")
			has(t, piano[6], `<Spanner type="Slur"><prev><location><measures>-2</measures>`)
		}},
		"right after an ending": {6, 1, nil, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[4], "</Volta><next><location><measures>2</measures></location>")
			has(t, sax[6], `<Spanner type="Volta"><prev><location><measures>-2</measures>`)
			has(t, sax[7], "<beginText>2</beginText>")
		}},
		"before a new time and key": {8, 2, nil, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[9], "<duration>1/1</duration>")
			has(t, sax[10], "<KeySig>", "<sigN>3</sigN>", "<tempo>1.33333</tempo>")
		}},
		"at the end": {12, 3, nil, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[14], "<duration>3/4</duration>", "<subtype>end</subtype>")
			hasNot(t, sax[11], "BarLine")
			has(t, sax[11], "<Fermata>")
		}},
		"at the start": {0, 1, nil, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[0], "<Clef>", "<KeySig>", "<TimeSig>", "<Tempo>", "<duration>1/1</duration>")
			hasNot(t, sax[1], "<Clef>", "<KeySig>", "<TimeSig>", "<Tempo>")
			has(t, sax[1], "<b>Easy</b>", "<Dynamic>")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out := filepath.Join(t.TempDir(), "out.mscz")
			result, err := AddMeasures(partsFile, c.after, c.count, out, false)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(result.Lost, c.lost) || result.Measures != 12+c.count {
				t.Errorf("got %+v", result)
			}
			again := resave(t, out)
			checkCopies(t, again)
			for staff, notes := range allNotes(t, again) {
				want := slices.Insert(slices.Clone(before[staff]), c.after, slices.Repeat([]string{"R"}, c.count)...)
				if !slices.Equal(notes, want) {
					t.Errorf("%s:\n got %q\nwant %q", staff, notes, want)
				}
			}
			text := flat(t, again)
			c.check(t, staffOf(text, 1), staffOf(text, 2), staffOf(text, 6))
		})
	}
}

func TestRemoveMeasures(t *testing.T) {
	needsMuseScore(t)
	before := allNotes(t, partsFile)
	for name, c := range map[string]struct {
		first, last int
		lost        []string
		check       func(t *testing.T, sax, piano, bass []string)
	}{
		"inside a hairpin": {3, 4, []string{"rehearsal mark A in measure 3", "start repeat in measure 3", "Bass: the tie from measure 4 to 5"}, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[1], "</HairPin><next><location><measures>2</measures><fractions>-1/2</fractions>")
			hasNot(t, bass[2], "Tie")
		}},
		"the start of an ending and a slur": {5, 5, []string{"Piano: the slur from measure 5 to 6", "Bass: the tie from measure 4 to 5"}, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[4], "<beginText>1</beginText>", "</Volta><next><location><measures>1</measures></location>")
			has(t, sax[5], `<Spanner type="Volta"><prev><location><measures>-1</measures>`)
			hasNot(t, piano[4], "Slur")
		}},
		"the end of an ending, a hairpin and a slur": {6, 6, []string{"end repeat in measure 6", "Piano: the slur from measure 5 to 6"}, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[4], "</Volta><next><location><measures>1</measures></location>")
			has(t, sax[1], "</HairPin><next><location><measures>4</measures><fractions>-1/2</fractions>")
			has(t, sax[5], `<Spanner type="HairPin"><prev><location><measures>-4</measures><fractions>1/2</fractions>`)
		}},
		"a whole ending": {5, 6, []string{"first or second ending in measure 5", "end repeat in measure 6", "Bass: the tie from measure 4 to 5"}, func(t *testing.T, sax, piano, bass []string) {
			hasNot(t, sax[4], "<beginText>1", `<prev><location><measures>-2`)
			has(t, sax[4], "<beginText>2</beginText>")
		}},
		"where the time and key change": {9, 9, nil, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[8], "<KeySig>", "<sigN>3</sigN>", "<tempo>1.33333</tempo>", "<RehearsalMark>")
		}},
		"the start": {1, 2, nil, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[0], "<Clef>", "<KeySig>", "<TimeSig>", "<Tempo>", "<startRepeat/>", "</HairPin><next><location><measures>3</measures></location>")
			has(t, sax[3], `<Spanner type="HairPin"><prev><location><measures>-3</measures></location>`)
		}},
		"the end": {8, 12, []string{"rehearsal mark B in measure 10"}, func(t *testing.T, sax, piano, bass []string) {
			has(t, sax[6], "<subtype>end</subtype>")
			has(t, sax[6], "<beginText>2</beginText>")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out := filepath.Join(t.TempDir(), "out.mscz")
			result, err := RemoveMeasures(partsFile, c.first, c.last, out, false)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(result.Lost, c.lost) || result.Measures != 12-(c.last-c.first+1) {
				t.Errorf("got %+v", result)
			}
			again := resave(t, out)
			checkCopies(t, again)
			for staff, notes := range allNotes(t, again) {
				want := slices.Delete(slices.Clone(before[staff]), c.first-1, c.last)
				if !slices.Equal(notes, want) {
					t.Errorf("%s:\n got %q\nwant %q", staff, notes, want)
				}
			}
			text := flat(t, again)
			c.check(t, staffOf(text, 1), staffOf(text, 2), staffOf(text, 6))
		})
	}
}

// Taking out measures that were just put in gives the old score back.
func TestAddAndRemoveMeasures(t *testing.T) {
	needsMuseScore(t)
	want := flat(t, resave(t, partsFile))
	for after := range 13 {
		if after == 1 || after == 4 {
			continue // a tie is lost there
		}
		t.Run(fmt.Sprint(after), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			more, back := filepath.Join(dir, "more.mscz"), filepath.Join(dir, "back.mscz")
			if _, err := AddMeasures(partsFile, after, 3, more, false); err != nil {
				t.Fatal(err)
			}
			if _, err := RemoveMeasures(more, after+1, after+3, back, false); err != nil {
				t.Fatal(err)
			}
			got := flat(t, resave(t, back))
			for i := range want {
				if i == len(got) || got[i] != want[i] {
					t.Fatalf("differs:\n got …%s\nwant …%s", got[max(0, i-300):min(len(got), i+200)], want[max(0, i-300):min(len(want), i+200)])
				}
			}
		})
	}
}

func TestBadMeasures(t *testing.T) {
	for name, c := range map[string]struct {
		change func(out string) (*MeasuresResult, error)
		want   string
	}{
		"after the end": {func(out string) (*MeasuresResult, error) { return AddMeasures(partsFile, 13, 1, out, false) }, "has 12 measures"},
		"none":          {func(out string) (*MeasuresResult, error) { return AddMeasures(partsFile, 1, 0, out, false) }, "at least one"},
		"past the end":  {func(out string) (*MeasuresResult, error) { return RemoveMeasures(partsFile, 12, 13, out, false) }, "has 12 measures"},
		"all of them":   {func(out string) (*MeasuresResult, error) { return RemoveMeasures(partsFile, 1, 12, out, false) }, "every measure"},
		"the score itself": {func(out string) (*MeasuresResult, error) {
			return RemoveMeasures(partsFile, 1, 1, partsFile, false)
		}, "already exists"},
	} {
		out := filepath.Join(t.TempDir(), "out.mscz")
		if _, err := c.change(out); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v", name, err)
		}
		if exists(out) {
			t.Errorf("%s: it wrote a file", name)
		}
	}
}

func has(t *testing.T, text string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !strings.Contains(text, want) {
			t.Errorf("no %s in\n%s", want, text)
		}
	}
}

func hasNot(t *testing.T, text string, unwanted ...string) {
	t.Helper()
	for _, bad := range unwanted {
		if strings.Contains(text, bad) {
			t.Errorf("there is %s in\n%s", bad, text)
		}
	}
}
