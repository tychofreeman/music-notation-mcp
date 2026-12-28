package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// unreadable stands for a measure that the notation can't express, where a
// staff's text is expected.
type unreadable struct{}

// EditResult says what an edit did.
type EditResult struct {
	Path    string
	Changed []int     // measure numbers
	Lost    []string  // markings that went with the notes they were on
	Now     *PartText // the measures as they read after the edit
}

// Summary describes the edit in a few lines.
func (r *EditResult) Summary() string {
	if len(r.Changed) == 0 {
		return "Wrote " + r.Path + ". Those measures already had these notes, so nothing changed."
	}
	var numbers []string
	for _, n := range r.Changed {
		numbers = append(numbers, fmt.Sprint(n))
	}
	word := "measure"
	if len(numbers) > 1 {
		word = "measures"
	}
	text := fmt.Sprintf("Wrote %s. Changed %s in %s %s.", r.Path, r.Now.Part, word, strings.Join(numbers, ", "))
	if r.Now.Pitch != "" {
		text += "\nPitch: " + r.Now.Pitch
	}
	if r.Lost != nil {
		text += "\nThese were attached to notes that were replaced, so they are gone:\n  " + strings.Join(r.Lost, "\n  ")
	}
	return text
}

// EditPart replaces measures of one staff in an existing score, and writes the
// result to out. The edit is a PartText in JSON; null for a measure leaves it
// alone. Everything else in the file stays as it was. Like Create, it replaces
// an existing file only with force, even the score itself.
func EditPart(path string, edit []byte, out string, force bool) (*EditResult, error) {
	f, err := openScore(path)
	if err != nil {
		return nil, err
	}
	if ext := strings.ToLower(filepath.Ext(out)); ext != ".mscz" && ext != ".mscx" || ext == ".mscz" && f.mscz == nil {
		return nil, scoreErrorf("output must be the same kind of file as the score (.mscz or .mscx): %s", out)
	}
	if err := checkOutput(out, force); err != nil {
		return nil, err
	}
	result, err := f.edit(edit)
	if err != nil {
		return nil, err
	}
	data := f.mscx
	if strings.EqualFold(filepath.Ext(out), ".mscz") {
		if data, err = repack(f.mscz, f.mscx); err != nil {
			return nil, err
		}
	}
	result.Path = out
	return result, save(out, data, force)
}

// edit changes the file in memory.
func (f *scoreFile) edit(data []byte) (*EditResult, error) {
	request, err := readEdit(data)
	if err != nil {
		return nil, err
	}
	p, old, err := f.staff(request.part, &request.staff)
	if err != nil {
		return nil, err
	}
	if err := f.checkEditable(p, request.staff, old); err != nil {
		return nil, err
	}
	first, last := request.first, request.first+len(request.measures)-1
	if last > len(old.measures) {
		return nil, scoreErrorf("the edit covers measures %d to %d, but the score has only %d", first, last, len(old.measures))
	}

	wanted, err := old.replaceTexts(p, request)
	if err != nil {
		return nil, err
	}
	new, instrument, err := wanted.throughMuseScore(old)
	if err != nil {
		return nil, err
	}
	e := newStaffEdit(old, new)
	for i := first - 1; i < last; i++ {
		text, given := request.measures[i-first+1].(string)
		if m := old.measures[i]; given && (m.trouble != "" || m.text() != formatMeasure(wanted.staff.Measures[i])) {
			if !sameNotes(new.measures[i], wanted.staff.Measures[i]) {
				return nil, scoreErrorf("measure %d: MuseScore read %q as %q, so nothing was written", i+1, text, new.measures[i].text())
			}
			e.changed[i] = true
		}
	}
	changes, err := e.changes()
	if err != nil {
		return nil, err
	}
	changes = append(changes, f.missingDrums(p, new.file, instrument)...)
	edited := &scoreFile{mscz: f.mscz, mscx: applyChanges(f.mscx, changes)}
	if err := edited.parse(); err != nil {
		return nil, fmt.Errorf("the edit would have damaged the file, so nothing was written: %w", err)
	}

	// Read it all back, to be sure that the edit did what it should and no more.
	p, now, err := edited.staff(fmt.Sprint(p.number), &request.staff)
	if err != nil {
		return nil, err
	}
	if len(now.measures) != len(old.measures) {
		return nil, scoreErrorf("the edit would have changed the number of measures, so nothing was written")
	}
	result := &EditResult{Lost: e.lost}
	for i, m := range now.measures {
		want := old.measures[i]
		if e.changed[i] {
			want = new.measures[i]
			result.Changed = append(result.Changed, i+1)
		}
		if m.text() != want.text() || m.trouble != want.trouble {
			return nil, scoreErrorf("the edit would have made measure %d read %q instead of %q, so nothing was written", i+1, m.text(), want.text())
		}
	}
	result.Now = edited.textOf(p, request.staff, now, first, last)
	*f = *edited
	return result, nil
}

type editRequest struct {
	part         string
	staff, first int
	measures     []any // strings, or nil to leave a measure alone
}

func readEdit(data []byte) (*editRequest, error) {
	v, err := decode(data)
	if err != nil {
		return nil, err
	}
	fields, ok := v.(map[string]any)
	if !ok {
		return nil, scoreErrorf("the edit must be a JSON object")
	}
	var found problems
	o := object{fields, "edit", &found}
	// What reading gives can be sent back whole.
	o.allowOnly("part", "staff", "first_measure", "measures", "pitch", "not_shown")
	r := &editRequest{measures: o.list("measures")}
	if n, isNumber := fields["part"].(json.Number); isNumber {
		r.part = n.String()
	} else {
		r.part = o.text("part")
	}
	if o.has("staff") {
		if r.staff, ok = wholeNumber(fields["staff"]); !ok || r.staff < 1 {
			found.add("edit: 'staff' must be a number from 1")
		}
	}
	if r.first, ok = wholeNumber(fields["first_measure"]); !ok || r.first < 1 {
		found.add("edit: 'first_measure' must be a number from 1")
	}
	if len(r.measures) == 0 {
		found.add("edit: 'measures' must be a list with at least one measure")
	}
	if len(found) > 0 {
		return nil, &ScoreError{found}
	}
	return r, nil
}

// checkEditable refuses what an edit could break.
func (f *scoreFile) checkEditable(p *scorePart, staff int, s *staffMusic) error {
	if f.root.child("Score") != nil {
		return scoreErrorf("this score has separate parts (File > Parts in MuseScore), which an edit would leave out of step. " +
			"Delete them there first, and generate them again afterwards")
	}
	n := p.staves[staff-1]
	if n.child("linkedTo") != nil {
		return scoreErrorf("%s has linked staves, such as notes with tablature, which musetool can't edit yet", p.name)
	}
	if t := n.child("StaffType"); t != nil && t.attr("group") == "tablature" {
		return scoreErrorf("%s is tablature, which musetool can't edit yet", p.name)
	}
	for _, m := range s.measures {
		for _, v := range m.voices {
			for _, piece := range v.pieces {
				if piece.node != nil && piece.node.name == "InstrumentChange" {
					return scoreErrorf("%s changes instrument in measure %d, which musetool can't edit yet", p.name, m.number)
				}
			}
		}
	}
	return nil
}

// wantedStaff is the whole staff as it should become.
type wantedStaff struct {
	part  Part
	staff *Staff
	info  []Measure
}

// replaceTexts puts the new measures between the ones that stay, and checks
// how they fit together. Problems that were in the score already are let be.
func (s *staffMusic) replaceTexts(p *scorePart, r *editRequest) (*wantedStaff, error) {
	where := p.name
	if len(p.staves) > 1 {
		where = fmt.Sprintf("%s, staff %d", where, r.staff)
	}
	before, after := &Staff{where: where}, &Staff{where: where, Clef: s.clef}
	for _, m := range s.measures {
		var text any = unreadable{}
		if m.trouble == "" {
			text = m.text()
		}
		before.raw = append(before.raw, text)
	}
	after.raw = slices.Clone(before.raw)
	var touched []string
	for i, text := range r.measures {
		if text != nil {
			after.raw[r.first-1+i] = text
			touched = append(touched, fmt.Sprintf("%s, measure %d", where, r.first+i))
		}
	}

	part := Part{Name: p.name, Staves: []*Staff{after}, Drums: s.drums,
		Instrument: &Instrument{Kind: "Edited", Name: p.name, Transpose: s.transpose}}
	if s.drums {
		part.Instrument = FindInstrument("Drums")
	}
	if s.file.concertPitch() {
		part.Instrument.Transpose = Interval{}
	}
	var already, all, found problems
	readStaff(before, s.info, s.drums, &already)
	readStaff(after, s.info, s.drums, &all)
	for _, text := range all {
		ours := slices.ContainsFunc(touched, func(measure string) bool {
			return strings.HasPrefix(text, measure+":") || strings.HasPrefix(text, measure+",")
		})
		if ours || !slices.Contains(already, text) {
			found = append(found, text)
		}
	}
	part.rejectStrings(&found)
	if len(found) > 0 {
		return nil, &ScoreError{found}
	}
	return &wantedStaff{part, after, s.info}, nil
}

// throughMuseScore has MuseScore write the staff in its own format. It also
// returns what MuseScore says about the instrument.
func (w *wantedStaff) throughMuseScore(old *staffMusic) (*staffMusic, *node, error) {
	tmp, err := os.MkdirTemp("", "musetool")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(tmp)
	xml, mscx := filepath.Join(tmp, "staff.musicxml"), filepath.Join(tmp, "staff.mscx")
	score := &Score{Title: "Edit", Parts: []Part{w.part}, Measures: w.info}
	if err := os.WriteFile(xml, score.MusicXML(), 0o600); err != nil {
		return nil, nil, err
	}
	if _, err := Convert(xml, mscx, false); err != nil {
		return nil, nil, err
	}
	f, err := openScore(mscx)
	if err != nil {
		return nil, nil, err
	}
	p, err := f.part("1")
	if err != nil {
		return nil, nil, err
	}
	music, err := f.music(p, 1)
	if err != nil {
		return nil, nil, err
	}
	new := f.readMusic(p, music)
	if len(new.measures) != len(old.measures) {
		return nil, nil, scoreErrorf("MuseScore made %d measures out of %d, so nothing was written", len(new.measures), len(old.measures))
	}
	for i, m := range new.measures {
		if m.length != old.measures[i].length {
			return nil, nil, scoreErrorf("MuseScore changed the length of measure %d, so nothing was written", i+1)
		}
	}
	return new, p.node.child("Instrument"), nil
}

// sameNotes compares a measure that MuseScore wrote with what was asked for.
func sameNotes(m *measureMusic, voices [][]Event) bool {
	if m.trouble != "" {
		return false
	}
	got, _ := parseMeasure(m.text(), slices.ContainsFunc(voices, func(events []Event) bool {
		return slices.ContainsFunc(events, func(e Event) bool { return !e.isRest() && e.Pitches[0].Drum != "" })
	}))
	return slices.EqualFunc(got, voices, func(a, b []Event) bool {
		return slices.EqualFunc(a, b, func(a, b Event) bool { return a.sameNote(&b) && a.Tied == b.Tied })
	})
}

// sameNote compares pitches and rhythm, but no markings.
func (e *Event) sameNote(b *Event) bool {
	pitches := func(e *Event) []string {
		var names []string
		for _, p := range e.Pitches {
			names = append(names, p.String())
		}
		slices.Sort(names)
		return names
	}
	return e.WholeMeasure == b.WholeMeasure && e.NoteType == b.NoteType && e.Dots == b.Dots && e.Grace == b.Grace &&
		e.Tuplet.Actual == b.Tuplet.Actual && e.Tuplet.Normal == b.Tuplet.Normal && slices.Equal(pitches(e), pitches(b))
}

// missingDrums adds to a drum set the drums that the part didn't use before.
func (f *scoreFile) missingDrums(p *scorePart, from *scoreFile, instrument *node) []change {
	if !p.drums {
		return nil
	}
	in := p.node.child("Instrument")
	known, text := map[string]bool{}, ""
	at := in.child("useDrumset").end
	for _, d := range in.all("Drum") {
		known[d.attr("pitch")] = true
		at = d.end
	}
	for _, d := range instrument.all("Drum") {
		if !known[d.attr("pitch")] {
			text += "\n        " + from.raw(d)
		}
	}
	if text == "" {
		return nil
	}
	return []change{{at, at, text}}
}
