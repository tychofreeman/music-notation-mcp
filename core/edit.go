package core

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// unreadable stands for a measure that the notation can't express, where a
// staff's text is expected.
type unreadable struct{}

// EditResult says what an edit did.
type EditResult struct {
	Path       string
	Changed    []int     // numbers of the measures with other notes or markings
	Chords     []int     // those with other chord symbols
	Tempos     []int     // those with another tempo
	LineBreaks []int     // those with a line break after them that is new or gone
	Lost       []string  // markings that went with the notes they were on
	Now        *PartText // the measures as they read after the edit, if it gave any
}

// Summary describes the edit in a few lines.
func (r *EditResult) Summary() string {
	part, pitch := "", ""
	if r.Now != nil {
		part, pitch = r.Now.Part, r.Now.Pitch
	}
	text := fmt.Sprintf("Wrote %s.", r.Path)
	for _, did := range []struct {
		what     string
		measures []int
	}{{part, r.Changed}, {"the chord symbols of " + part, r.Chords}, {"the tempo", r.Tempos}, {"the line breaks", r.LineBreaks}} {
		if did.measures != nil {
			text += fmt.Sprintf(" Changed %s in %s.", did.what, measureList(did.measures))
		}
	}
	if r.Changed == nil && r.Chords == nil {
		pitch = ""
		if r.Tempos == nil && r.LineBreaks == nil {
			text += " The score had all of this already, so nothing changed."
		}
	}
	if pitch != "" {
		text += "\nPitch: " + pitch
	}
	if r.Lost != nil {
		text += "\nThese were attached to notes that were replaced, so they are gone:\n  " + strings.Join(r.Lost, "\n  ")
	}
	return text
}

// EditPart replaces measures of one staff in an existing score or the chord
// symbols above them, or changes tempos and line breaks, and writes the result
// to out. The edit is a PartText in JSON, with changes as in a description. Null
// for a measure leaves it alone. Tablature and separate parts that show the same staff follow.
// Everything else in the file stays as it was. Like Create, it replaces an
// existing file only with force, even the score itself.
func EditPart(path string, edit []byte, out string, force bool) (*EditResult, error) {
	var result *EditResult
	err := changeScore(path, out, force, func(f *scoreFile) (edited *scoreFile, err error) {
		edited, result, err = f.edit(edit)
		return edited, err
	})
	if err != nil {
		return nil, err
	}
	result.Path = out
	return result, nil
}

// changeScore writes a changed version of a score to out. The change gets a
// file whose links have names, and returns one like it.
func changeScore(path, out string, force bool, change func(f *scoreFile) (*scoreFile, error)) error {
	f, err := openScore(path)
	if err != nil {
		return err
	}
	if ext := strings.ToLower(filepath.Ext(out)); ext != ".mscz" && ext != ".mscx" || ext == ".mscz" && f.mscz == nil {
		return scoreErrorf("output must be the same kind of file as the score (.mscz or .mscx): %s", out)
	}
	if err := checkOutput(out, force); err != nil {
		return err
	}
	for _, step := range []func(f *scoreFile) (*scoreFile, error){
		(*scoreFile).withoutMultiRests, (*scoreFile).nameLinks, change, (*scoreFile).writeLinks,
	} {
		if f, err = step(f); err != nil {
			return err
		}
	}
	data := f.mscx
	if strings.EqualFold(filepath.Ext(out), ".mscz") {
		if data, err = repack(f.mscz, f.mscx); err != nil {
			return err
		}
	}
	return save(out, data, force)
}

// edit returns the file with an edit made.
func (f *scoreFile) edit(data []byte) (*scoreFile, *EditResult, error) {
	request, err := readEdit(data)
	if err != nil {
		return nil, nil, err
	}
	edited, result := f, &EditResult{}
	var found problems
	try := func(given []any, change func() (*scoreFile, error)) error {
		if len(given) == 0 {
			return nil
		}
		next, err := change()
		var wrong *ScoreError
		if errors.As(err, &wrong) { // go on, to report everything at once
			for _, text := range wrong.Problems {
				if !slices.Contains(found, text) {
					found = append(found, text)
				}
			}
			return nil
		}
		if err == nil {
			edited = next
		}
		return err
	}
	err = cmp.Or(
		try(request.measures, func() (*scoreFile, error) {
			next, notes, err := edited.editNotes(request)
			if err == nil {
				result = notes
			}
			return next, err
		}),
		try(request.chords, func() (next *scoreFile, err error) {
			next, result.Chords, err = edited.editChords(request)
			return next, err
		}),
		try(request.changes, func() (*scoreFile, error) { return edited.editMarks(request, result) }),
	)
	if err != nil {
		return nil, nil, err
	}
	if len(found) > 0 {
		return nil, nil, &ScoreError{found}
	}
	if n := max(len(request.measures), len(request.chords)); n > 0 {
		p, s, err := edited.staff(request.part, &request.staff)
		if err != nil {
			return nil, nil, err
		}
		result.Now = edited.textOf(p, request.staff, s, request.first, request.first+n-1)
	}
	return edited, result, nil
}

func (f *scoreFile) editNotes(request *editRequest) (*scoreFile, *EditResult, error) {
	p, shown, err := f.staff(request.part, &request.staff)
	if err != nil {
		return nil, nil, err
	}
	copies, err := f.copies(p, request.staff)
	if err != nil {
		return nil, nil, err
	}
	if err := checkEditable(copies); err != nil {
		return nil, nil, err
	}
	first, last := request.first, request.first+len(request.measures)-1
	if last > len(shown.measures) {
		return nil, nil, scoreErrorf("the edit covers measures %d to %d, but the score has only %d", first, last, len(shown.measures))
	}
	wanted, err := shown.replaceTexts(p, request)
	if err != nil {
		return nil, nil, err
	}
	for _, c := range copies {
		c.want = wanted.only(c.shows(copies[0]))
		c.want.Clef = c.old.clef
		if c.old.tab {
			c.want.Tab = c.part.tuning
		}
	}
	if err := convertCopies(copies, shown.info); err != nil {
		return nil, nil, err
	}

	var changes []change
	var lost []string
	rebuilt := map[int]bool{}
	given := func(i int) bool { return i >= first-1 && i < last && request.measures[i-first+1] != nil }
	for _, c := range copies {
		if err := c.compare(copies[0], given); err != nil {
			return nil, nil, err
		}
		mine, err := c.edit.changes()
		if err != nil {
			return nil, nil, err
		}
		changes = append(changes, mine...)
		changes = append(changes, c.file.missingDrums(c.part, c.edit.new.file, c.instrument)...)
		for _, text := range c.edit.lost {
			if !slices.Contains(lost, text) {
				lost = append(lost, text)
			}
		}
		maps.Copy(rebuilt, c.edit.rebuilt)
	}
	edited, err := f.changed(changes)
	if err != nil {
		return nil, nil, err
	}

	// Read it all back, to be sure that the edit did what it should and no more.
	now, err := edited.copies(edited.parts()[p.number-1], request.staff)
	if err != nil {
		return nil, nil, err
	}
	for i, c := range copies {
		if err := c.edit.check(now[i].old); err != nil {
			return nil, nil, err
		}
	}
	if edited, err = edited.joinCopies([][]*staffCopy{now}, rebuilt); err != nil {
		return nil, nil, err
	}
	_, after, err := edited.staff(fmt.Sprint(p.number), &request.staff)
	if err != nil {
		return nil, nil, err
	}
	result := &EditResult{Lost: lost}
	for i := range after.measures {
		if slices.ContainsFunc(copies, func(c *staffCopy) bool { return c.edit.changed[i] }) {
			result.Changed = append(result.Changed, i+1)
		}
	}
	return edited, result, nil
}

// check compares the staff after the edit with what it should be.
func (e *staffEdit) check(now *staffMusic) error {
	if len(now.measures) != len(e.old.measures) {
		return scoreErrorf("the edit would have changed the number of measures, so nothing was written")
	}
	for i, m := range now.measures {
		want := e.old.measures[i]
		if e.changed[i] {
			want = e.new.measures[i]
		}
		if m.text() != want.text() || m.trouble != want.trouble {
			return scoreErrorf("the edit would have made measure %d read %q instead of %q, so nothing was written", i+1, m.text(), want.text())
		}
	}
	return nil
}

type editRequest struct {
	part         string
	staff, first int
	measures     []any // strings, or nil to leave a measure alone
	chords       []any // the same, for the chord symbols
	changes      []any // as in a description, for the tempo and line breaks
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
	o.allowOnly("part", "staff", "first_measure", "measures", "chords", "changes", "pitch", "not_shown")
	r := &editRequest{measures: o.list("measures"), chords: o.list("chords"), changes: o.list("changes")}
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
	onStaff := len(r.measures)+len(r.chords) > 0
	if r.first, ok = wholeNumber(fields["first_measure"]); (onStaff || len(r.changes) == 0) && (!ok || r.first < 1) {
		found.add("edit: 'first_measure' must be a number from 1")
	}
	if !onStaff && len(r.changes) == 0 {
		found.add("edit: give 'measures', 'chords' or 'changes', as a list with at least one entry")
	}
	if len(found) > 0 {
		return nil, &ScoreError{found}
	}
	return r, nil
}

// checkEditable refuses what an edit could break. The first copy is the staff
// to edit.
func checkEditable(copies []*staffCopy) error {
	edited := copies[0]
	name := edited.part.name
	if edited.old.tab {
		if edited.old.tuning == nil {
			return scoreErrorf("%s is tablature, but the file doesn't say how the strings are tuned", name)
		}
		for _, c := range copies {
			if c.score == 0 && !c.old.tab {
				return scoreErrorf("staff %d of %s is tablature that follows staff %d. Edit that one instead; string= chooses strings",
					edited.staff, name, c.staff)
			}
		}
	}
	for _, m := range edited.old.measures {
		for _, v := range m.voices {
			for _, piece := range v.pieces {
				if piece.node != nil && piece.node.name == "InstrumentChange" {
					return scoreErrorf("%s changes instrument in measure %d, which musetool can't edit yet", name, m.number)
				}
			}
		}
	}
	return nil
}

// replaceTexts puts the new measures between the ones that stay, and checks
// how they fit together. Problems that were in the score already are let be.
func (s *staffMusic) replaceTexts(p *scorePart, r *editRequest) (*Staff, error) {
	where := p.name
	if len(p.staves) > 1 {
		where = fmt.Sprintf("%s, staff %d", where, r.staff)
	}
	before, after := &Staff{where: where}, &Staff{where: where}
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

	var already, all, found problems
	for staff, wrong := range map[*Staff]*problems{before: &already, after: &all} {
		readStaff(staff, s.info, s.drums, wrong)
		part := Part{Staves: []*Staff{staff}}
		if s.tuning == nil {
			part.rejectStrings(wrong)
		} else {
			s.tuning.placeOnStrings(staff, wrong)
		}
		if s.tab {
			part.rejectClefs(wrong)
		}
	}
	for _, text := range all {
		ours := slices.ContainsFunc(touched, func(measure string) bool {
			return strings.HasPrefix(text, measure+":") || strings.HasPrefix(text, measure+",")
		})
		if ours || !slices.Contains(already, text) {
			found = append(found, text)
		}
	}
	if len(found) > 0 {
		return nil, &ScoreError{found}
	}
	return after, nil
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

// measureList names measures by number, such as "measures 1, 4".
func measureList(numbers []int) string {
	word := "measure"
	if len(numbers) > 1 {
		word = "measures"
	}
	return word + " " + strings.ReplaceAll(strings.Trim(fmt.Sprint(numbers), "[]"), " ", ", ")
}
