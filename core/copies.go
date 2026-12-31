package core

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// staffCopy is one of the places that show the music of a staff: the staff
// itself, its tablature, or the same in a separate part.
type staffCopy struct {
	file  *scoreFile // the score or the separate part it is in
	score int        // 0 for the score itself
	part  *scorePart
	staff int // from 1, within the part
	old   *staffMusic

	want       *Staff // the whole staff as it should become
	edit       *staffEdit
	instrument *node // what MuseScore says about the instrument, for new drums
}

// shows says which kinds of marking belong on a copy of an edited staff. A
// tablature often leaves out what the standard staff already says, so a copy
// gets what it had. The same staff in a separate part also gets what is new.
func (c *staffCopy) shows(edited *staffCopy) map[string]bool {
	mine, theirs := c.old.kinds(), edited.old.kinds()
	shows := map[string]bool{}
	for kind := range (&Event{}).kinds() {
		shows[kind] = c.shown(edited, mine[kind], theirs[kind])
	}
	shows["clef"] = shows["clef"] && c.alike(edited)
	return shows
}

// compare finds the measures to replace, among those given, and makes sure
// that MuseScore wrote what they should be.
func (c *staffCopy) compare(edited *staffCopy, given func(measure int) bool) error {
	for i, m := range c.old.measures {
		want := c.want.Measures[i]
		if !given(i) || m.trouble == "" && m.sameAs(want) {
			continue
		}
		new := c.edit.new.measures[i]
		if !sameNotes(new, want) || c.old.tab && !slices.Equal(new.strings(), stringsOf(want)) {
			return scoreErrorf("measure %d: MuseScore read %q as %q, so nothing was written", i+1, formatMeasure(want), new.text())
		}
		if first := edited.old.measures[i]; first.trouble != m.trouble || first.notes() != m.notes() {
			return scoreErrorf("measure %d has other notes in the score than in %s, so an edit can't keep them in step. "+
				"In MuseScore, delete that separate part or linked staff and make it again", i+1, c.name())
		}
		c.edit.changed[i] = true
	}
	return nil
}

func (c *staffCopy) name() string {
	if c.score > 0 {
		return fmt.Sprintf("the separate part %q", c.file.root.value("name"))
	}
	return fmt.Sprintf("staff %d of %s", c.staff, c.part.name)
}

// shown says whether something new belongs on a copy of an edited staff, given
// which of the two had things like it.
func (c *staffCopy) shown(edited *staffCopy, mine, theirs bool) bool {
	return c == edited || mine || c.alike(edited) && !theirs
}

// alike reports whether a copy is the edited staff, or the same in a separate
// part.
func (c *staffCopy) alike(edited *staffCopy) bool {
	return c == edited || c.score > 0 && c.old.tab == edited.old.tab
}

// copies finds every place that shows the music of a staff. The staff itself
// comes first.
func (f *scoreFile) copies(p *scorePart, staff int) ([]*staffCopy, error) {
	id := linkedStaff(p.staves[staff-1], true)
	var all []*staffCopy
	for i, score := range f.scores() {
		for _, q := range score.parts() {
			for j, n := range q.staves {
				if linkedStaff(n, i == 0) != id {
					continue
				}
				s, err := score.readMusic(q, j+1)
				if err != nil {
					return nil, err
				}
				c := &staffCopy{file: score, score: i, part: q, staff: j + 1, old: s}
				if i == 0 && q.number == p.number && j+1 == staff {
					all = slices.Insert(all, 0, c)
				} else {
					all = append(all, c)
				}
			}
		}
	}
	return all, nil
}

// restring gives a tablature that MuseScore made from MusicXML the tuning and
// the strings it should have.
func (f *scoreFile) restring(p *scorePart, staff int, want *Staff) ([]change, error) {
	music, err := f.readMusic(p, staff)
	if err != nil {
		return nil, err
	}
	return append(f.retune(p, want.Tab), music.putOnStrings(want)...), nil
}

// retune gives a part its tuning. MuseScore 3.2 takes it from the MusicXML, but
// 3.6 puts that of its own instrument in its place.
func (f *scoreFile) retune(p *scorePart, t Tuning) []change {
	data := p.node.child("Instrument", "StringData")
	if data == nil {
		return nil
	}
	shift := 0
	if f.writtenStrings {
		shift = p.transpose[1]
	}
	text := "<StringData><frets>25</frets>" // as many as MuseScore gives a tuning from MusicXML
	for _, open := range t {
		text += fmt.Sprintf("<string>%d</string>", open.semitones()+12-shift)
	}
	return []change{{data.start, data.end, text + "</StringData>"}}
}

func isTab(staff *node) bool {
	t := staff.child("StaffType")
	return t != nil && t.attr("group") == "tablature"
}

// showStrings has the notation name the string of a note where musetool would
// have put it on another one.
func (s *staffMusic) showStrings() {
	chosen := &Staff{}
	var real []*Event
	for _, m := range s.measures {
		var voices [][]Event
		for _, v := range m.voices {
			var events []Event
			for _, e := range v.events() {
				events = append(events, *e)
				real = append(real, e)
			}
			voices = append(voices, events)
		}
		chosen.Measures = append(chosen.Measures, voices)
	}
	// Naming a string for one note can move those around it, such as the next one
	// if they are tied.
	for changed := true; changed; {
		changed = false
		var ignored problems
		s.tuning.placeOnStrings(chosen, &ignored)
		i := 0
		tied := map[int]bool{} // by voice: the note before was changed, and is tied
		for _, voices := range chosen.Measures {
			for v, events := range voices {
				for k := range events {
					e := real[i]
					i++
					differs := e.StringChoice == nil && !slices.Equal(e.Strings, events[k].Strings)
					if differs && !tied[v] {
						e.StringChoice, events[k].StringChoice = e.Strings, e.Strings
						changed = true
					}
					tied[v] = differs && e.Tied
				}
			}
		}
	}
}

// takeStrings adds what the linked tablature says about the notes of a
// standard staff.
func (s *staffMusic) takeStrings(tab *staffMusic) {
	s.tuning = tab.tuning
	for i, m := range s.measures {
		for v, voice := range m.voices {
			if i >= len(tab.measures) || v >= len(tab.measures[i].voices) {
				continue
			}
			theirs := tab.measures[i].voices[v].events()
			for k, e := range voice.events() {
				if k < len(theirs) && e.sameNote(theirs[k]) {
					e.StringChoice = theirs[k].StringChoice
				}
			}
		}
	}
}

// kinds names the kinds of marking anywhere on a staff.
func (s *staffMusic) kinds() map[string]bool {
	found := map[string]bool{}
	for _, m := range s.measures {
		for _, v := range m.voices {
			for _, e := range v.events() {
				for kind, has := range e.kinds() {
					found[kind] = found[kind] || has
				}
			}
		}
	}
	return found
}

// putOnStrings moves the notes of a tablature to the strings they should be
// on. MuseScore chooses strings of its own when it reads MusicXML.
func (s *staffMusic) putOnStrings(want *Staff) []change {
	var changes []change
	for i, m := range s.measures {
		for v, voice := range m.voices {
			if i >= len(want.Measures) || v >= len(want.Measures[i]) {
				continue
			}
			k := 0
			for _, p := range voice.pieces {
				if p.event == nil {
					continue
				}
				if k == len(want.Measures[i][v]) {
					break
				}
				e := want.Measures[i][v][k]
				k++
				if p.node == nil || !p.event.sameNote(&e) {
					continue
				}
				used := map[int]bool{}
				for n, note := range p.node.all("Note") {
					j := slices.IndexFunc(e.Pitches, func(q Pitch) bool { return q == p.event.Pitches[n] })
					for j >= 0 && used[j] && j+1 < len(e.Pitches) { // the same note on two strings
						j++
					}
					line, fret := note.child("string"), note.child("fret")
					if j < 0 || line == nil || fret == nil {
						continue
					}
					used[j] = true
					at, _ := want.Tab.fret(e.Pitches[j], e.Strings[j])
					changes = append(changes, change{line.start, line.end, fmt.Sprintf("<string>%d</string>", e.Strings[j]-1)},
						change{fret.start, fret.end, fmt.Sprintf("<fret>%d</fret>", at)})
				}
			}
		}
	}
	return changes
}

// convertCopies has MuseScore write every copy in its own format, each as a
// part of a score made for this.
func convertCopies(copies []*staffCopy, info []Measure) error {
	tmp, err := os.MkdirTemp("", "musetool")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	xml, mscx := filepath.Join(tmp, "staff.musicxml"), filepath.Join(tmp, "staff.mscx")
	score := &Score{Title: "Edit", Measures: info}
	for i, c := range copies {
		part := Part{Name: fmt.Sprint(i + 1), Staves: []*Staff{c.want}, Drums: c.old.drums,
			Instrument: &Instrument{Kind: "Edited", Name: c.part.name, Transpose: c.old.transpose}}
		if c.old.drums {
			part.Instrument = FindInstrument("Drums")
		}
		if c.old.tab || c.file.concertPitch() {
			part.Instrument.Transpose = Interval{}
		}
		score.Parts = append(score.Parts, part)
	}
	if err := os.WriteFile(xml, score.MusicXML(), 0o600); err != nil {
		return err
	}
	if _, err := Convert(xml, mscx, false); err != nil {
		return err
	}
	f, err := openScore(mscx)
	if err != nil {
		return err
	}
	if len(f.parts()) != len(copies) {
		return scoreErrorf("MuseScore made %d parts out of %d, so nothing was written", len(f.parts()), len(copies))
	}
	var changes []change
	for i, c := range copies {
		if c.old.tab {
			onStrings, err := f.restring(f.parts()[i], 1, c.want)
			if err != nil {
				return err
			}
			changes = append(changes, onStrings...)
		}
	}
	if f, err = f.changed(changes); err != nil {
		return err
	}
	for i, c := range copies {
		part := f.parts()[i]
		new, err := f.readMusic(part, 1)
		if err != nil {
			return err
		}
		if len(new.measures) != len(c.old.measures) {
			return scoreErrorf("MuseScore made %d measures out of %d, so nothing was written", len(new.measures), len(c.old.measures))
		}
		for j, m := range new.measures {
			if m.length != c.old.measures[j].length {
				return scoreErrorf("MuseScore changed the length of measure %d, so nothing was written", j+1)
			}
		}
		c.edit, c.instrument = newStaffEdit(c.old, new), part.node.child("Instrument")
	}
	return nil
}

// sameAs compares a measure with what it should be, whether or not a string is
// named for a note that would be on it anyway.
func (m *measureMusic) sameAs(want [][]Event) bool {
	voices := m.eachEvent(func(e *Event) Event {
		plain := *e
		plain.StringChoice = nil
		return plain
	})
	strings := stringsOf(voices)
	return formatMeasure(voices) == formatMeasure(want) && (strings == nil || slices.Equal(strings, stringsOf(want)))
}

// notes writes a measure without markings.
func (m *measureMusic) notes() string {
	return formatMeasure(m.eachEvent(func(e *Event) Event { return e.only(nil) }))
}

// strings lists the notes of a measure of tablature with their strings.
func (m *measureMusic) strings() []string {
	return stringsOf(m.eachEvent(func(e *Event) Event { return *e }))
}

func stringsOf(voices [][]Event) []string {
	var found []string
	for _, events := range voices {
		for _, e := range events {
			var chord []string
			for i, p := range e.Pitches {
				if e.Strings != nil {
					chord = append(chord, fmt.Sprintf("%s on %d", p, e.Strings[i]))
				}
			}
			slices.Sort(chord)
			found = append(found, chord...)
		}
	}
	return found
}
