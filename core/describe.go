package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Overview says what is in an existing score, before reading any of its notes.
type Overview struct {
	Title    string        `json:"title,omitempty"`
	Measures int           `json:"measures"`
	Parts    []PartSummary `json:"parts"`
	Changes  []Setting     `json:"settings"`
	// Separate has the names of the parts made with File > Parts. They follow
	// what happens in the score.
	Separate []string `json:"separate_parts,omitempty"`
}

// PartSummary describes one part of an existing score.
type PartSummary struct {
	Number     int    `json:"number"`
	Name       string `json:"name"`
	Instrument string `json:"instrument,omitempty"`
	Staves     int    `json:"staves"`
	Pitch      string `json:"pitch"`
	Tablature  string `json:"tablature,omitempty"`
}

// Setting is what changes at a measure. Keys are the sounding ones. The names
// are those of changes in a description.
type Setting struct {
	Measure   int     `json:"measure"`
	Key       string  `json:"key,omitempty"`
	Time      string  `json:"time,omitempty"`
	Tempo     float64 `json:"tempo,omitempty"` // quarter notes a minute
	TempoText string  `json:"tempo_text,omitempty"`
	Rehearsal string  `json:"rehearsal,omitempty"`
	LineBreak bool    `json:"line_break,omitempty"`
}

// PartText is some measures of one staff in the notation. Editing takes the
// same form that reading gives.
type PartText struct {
	Part  string `json:"part"`
	Staff int    `json:"staff,omitempty"`
	First int    `json:"first_measure"`
	// Measures has nil for a measure that the notation can't express. NotShown
	// says why, and what else the text leaves out.
	Measures []*string `json:"measures"`
	// Chords has the chord symbols over those measures, if there are any, and nil
	// for a measure with one that the notation can't express.
	Chords   []*string `json:"chords,omitempty"`
	Pitch    string    `json:"pitch,omitempty"`
	NotShown []string  `json:"not_shown,omitempty"`
}

// Describe reads what an existing score consists of.
func Describe(path string) (*Overview, error) {
	f, err := openScore(path)
	if err != nil {
		return nil, err
	}
	o := &Overview{}
	for _, t := range f.root.all("metaTag") {
		if t.attr("name") == "workTitle" {
			o.Title = strings.TrimSpace(t.text)
		}
	}
	for _, p := range f.parts() {
		o.Parts = append(o.Parts, PartSummary{p.number, p.name, p.instrument, len(p.staves), f.pitchNote(p), p.tablature()})
	}
	for _, n := range f.root.all("Score") {
		o.Separate = append(o.Separate, n.value("name"))
	}
	if len(o.Parts) == 0 {
		return nil, scoreErrorf("%s has no parts", path)
	}
	staves, err := f.allStaves()
	if err != nil {
		return nil, err
	}
	if len(staves) == 0 {
		return nil, scoreErrorf("%s has no staves", path)
	}
	s, marks := staves[0], tempos(staves)
	o.Measures = len(s.measures)
	for i, m := range s.measures {
		now := Setting{Measure: m.number}
		if k := s.info[i].Key; k != nil {
			now.Key = k.String()
		}
		if t := s.info[i].Time; t != nil {
			now.Time = fmt.Sprintf("%d/%d", t.Beats, t.BeatType)
		}
		for _, p := range m.voices[0].pieces {
			if p.node != nil && p.node.name == "RehearsalMark" {
				now.Rehearsal = plainText(p.node.child("text"))
			}
		}
		now.LineBreak = slices.ContainsFunc(breaks(staves, i), isLineBreak)
		tempo, before := tempoAt(marks, i)
		now.Tempo, now.TempoText = tempo.setting(before)
		if now != (Setting{Measure: m.number}) {
			o.Changes = append(o.Changes, now)
		}
	}
	return o, nil
}

func plainText(n *node) string {
	if n == nil {
		return ""
	}
	text := strings.TrimSpace(n.text)
	for _, k := range n.kids {
		text += plainText(k)
	}
	return text
}

// String names a key as a description does.
func (k *Key) String() string {
	tonic := k.Fifths + 15 // from F with two flats up
	if k.Mode == "minor" {
		tonic += 3
	}
	p := Pitch{Step: []int{3, 0, 4, 1, 5, 2, 6}[tonic%7], Alter: tonic/7 - 2}
	return fmt.Sprintf("%c%s %s", "CDEFGAB"[p.Step], alterNames[p.Alter], k.Mode)
}

// pitchNote says which pitch the notes are given at.
func (f *scoreFile) pitchNote(p *scorePart) string {
	switch {
	case p.drums:
		return "Drum names, not pitches."
	case p.transpose == Interval{}:
		return "Sounding pitch, which is also what is printed."
	case f.concertPitch():
		return "Sounding pitch, which is also what is printed while MuseScore's Concert Pitch button is on."
	}
	c := Pitch{Octave: 4}
	return fmt.Sprintf("Sounding pitch, as on a piano. The part itself is printed transposed: a sounding %s is printed as %s.",
		c, writtenPitch(c, p.transpose, 0))
}

// tablature says which staves of a part are tablature, and what they follow.
func (p *scorePart) tablature() string {
	var found []string
	for i, tab := range p.staves {
		if !isTab(tab) {
			continue
		}
		text := fmt.Sprintf("staff %d", i+1)
		for j, n := range p.staves {
			if !isTab(n) && linkedStaff(n, true) == linkedStaff(tab, true) {
				text += fmt.Sprintf(", which follows staff %d", j+1)
			}
		}
		found = append(found, text)
	}
	return strings.Join(found, "; ")
}

// ReadPart reads measures of an existing score, from first to last. Staff can
// be 0 if the part has only one, first 0 for the beginning and last 0 for the
// end.
func ReadPart(path, part string, staff, first, last int) (*PartText, error) {
	f, err := openScore(path)
	if err != nil {
		return nil, err
	}
	p, s, err := f.staff(part, &staff)
	if err != nil {
		return nil, err
	}
	first = max(first, 1)
	if last == 0 {
		last = len(s.measures)
	}
	if first > last || last > len(s.measures) {
		return nil, scoreErrorf("there are no measures %d to %d; the score has %d", first, last, len(s.measures))
	}
	return f.textOf(p, staff, s, first, last), nil
}

// staff finds a staff and reads it. It fills in the number of an only staff.
func (f *scoreFile) staff(part string, staff *int) (*scorePart, *staffMusic, error) {
	p, err := f.part(part)
	if err != nil {
		return nil, nil, err
	}
	if *staff == 0 {
		if len(p.staves) > 1 {
			return nil, nil, scoreErrorf("%s has %d staves; say which staff, counting from the top", p.name, len(p.staves))
		}
		*staff = 1
	}
	s, err := f.readMusic(p, *staff)
	if err != nil {
		return nil, nil, err
	}
	if len(s.measures) == 0 {
		return nil, nil, scoreErrorf("%s has no measures", p.name)
	}
	copies, err := f.copies(p, *staff)
	if err != nil {
		return nil, nil, err
	}
	for _, c := range copies {
		if c.old.tab && c.score == 0 && !s.tab {
			s.takeStrings(c.old)
		}
	}
	return p, s, nil
}

func (f *scoreFile) textOf(p *scorePart, staff int, s *staffMusic, first, last int) *PartText {
	t := &PartText{Part: p.name, First: first, Pitch: f.pitchNote(p)}
	if len(p.staves) > 1 {
		t.Staff = staff
	}
	if _, err := f.part(p.name); err != nil { // another part has the same name
		t.Part = fmt.Sprint(p.number)
	}
	var chords []*string
	hasChords := false
	for _, m := range s.measures[first-1 : last] {
		var text *string
		if m.trouble == "" {
			written := m.text()
			text = &written
		} else {
			t.NotShown = append(t.NotShown, fmt.Sprintf("measure %d: can't be written in this notation: %s", m.number, m.trouble))
		}
		t.Measures = append(t.Measures, text)
		if missing := s.notShown(m); len(missing) > 0 {
			t.NotShown = append(t.NotShown, fmt.Sprintf("measure %d: %s", m.number, strings.Join(missing, ", ")))
		}
		symbols, ok := s.chordText(m)
		hasChords = hasChords || !ok || symbols != ""
		if ok {
			chords = append(chords, &symbols)
		} else {
			chords = append(chords, nil)
		}
	}
	if hasChords {
		t.Chords = chords
	}
	return t
}

// JSON writes an Overview or a PartText for people and Claude to read. It
// leaves < and > alone, which are hairpins.
func JSON(v any) (string, error) {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	err := e.Encode(v)
	return b.String(), err
}
