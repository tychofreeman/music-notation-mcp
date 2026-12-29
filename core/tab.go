package core

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Tuning is the pitch of each open string, at sounding pitch, from the lowest
// line of the tablature up. The last one is string 1.
type Tuning []Pitch

const maxFret = 24

// tabDefaults are the usual tuning, and the clef for a standard staff, of the
// instruments that are often written in tablature.
var tabDefaults = map[string]struct{ tuning, clef string }{
	"AcousticGuitar": {"E2 A2 D3 G3 B3 E4", "treble8vb"},
	"ElectricGuitar": {"E2 A2 D3 G3 B3 E4", "treble8vb"},
	"ElectricBass":   {"E1 A1 D2 G2", "bass8vb"},
	"AcousticBass":   {"E1 A1 D2 G2", "bass8vb"},
	"FretlessBass":   {"E1 A1 D2 G2", "bass8vb"},
	"Contrabass":     {"E1 A1 D2 G2", "bass8vb"},
	"Ukulele":        {"G4 C4 E4 A4", "treble"},
	"Banjo":          {"G4 D3 G3 B3 D4", "treble8vb"},
	"Mandolin":       {"G3 D4 A4 E5", "treble"},
}

func parseTuning(names []string) (Tuning, error) {
	var t Tuning
	for _, name := range names {
		p, err := parsePitch(name)
		if err != nil {
			return nil, err
		}
		t = append(t, p)
	}
	return t, nil
}

// readTab reads a part's tab and tuning fields. It returns nil if the part has
// no tablature.
func readTab(o object, part *Part) Tuning {
	if !o.has("tab") {
		if o.has("tuning") {
			o.problems.add("%s: 'tuning' needs 'tab' as well", o.where)
		}
		return nil
	}
	part.hasTab = true
	kind := o.text("tab")
	if kind != "only" && kind != "linked" {
		o.problems.add("%s: tab must be 'only' or 'linked'", o.where)
	}
	if o.has("staves") {
		o.problems.add("%s: a part with 'tab' takes 'measures', not 'staves'", o.where)
	}
	if kind == "only" && o.has("clef") {
		o.problems.add("%s: a part with only tablature has no 'clef'", o.where)
	}
	part.Linked = kind == "linked"
	if part.Instrument == nil {
		return nil
	}

	names := strings.Fields(tabDefaults[part.Instrument.Kind].tuning)
	if o.has("tuning") {
		names = nil
		for _, v := range o.list("tuning") {
			name, _ := v.(string) // parseTuning rejects anything else
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		o.problems.add("%s: give a 'tuning', such as [\"E2\", \"A2\", \"D3\", \"G3\", \"B3\", \"E4\"] "+
			"with the lowest string first", o.where)
		return nil
	}
	tuning, err := parseTuning(names)
	if err != nil {
		o.problems.add("%s, tuning: %v", o.where, err)
	}
	return tuning
}

// placeOnStrings chooses a string for every note of a staff.
func (t Tuning) placeOnStrings(s *Staff, found *problems) {
	tied := map[int]*Event{} // by voice: the note before, if it is tied to this one
	for m, voices := range s.Measures {
		var earlier []placedEvent // in the voices already done, which keep their strings
		for v, events := range voices {
			where := fmt.Sprintf("%s, measure %d", s.where, m+1)
			if len(voices) > 1 {
				where = fmt.Sprintf("%s, voice %d", where, v+1)
			}
			var at Ticks
			var placed []placedEvent
			for i := range events {
				e := &events[i]
				var busy []int
				for _, p := range earlier {
					if p.start < at+max(e.Length, 1) && at < p.end {
						busy = append(busy, p.Strings...)
					}
				}
				if err := t.place(e, tied[v], busy); err != nil {
					found.add("%s: %v", where, err)
				}
				if e.Grace == "" {
					delete(tied, v)
					if e.Tied {
						tied[v] = e
					}
					placed = append(placed, placedEvent{e, at, at + e.Length})
				}
				at += e.Length
			}
			earlier = append(earlier, placed...)
		}
	}
}

type placedEvent struct {
	*Event
	start, end Ticks
}

// place chooses strings for one note or chord, keeping off the busy ones. It
// prefers the smallest stretch, then the lowest frets.
func (t Tuning) place(e, tiedFrom *Event, busy []int) error {
	if e.isRest() {
		return nil
	}
	if e.StringChoice != nil && len(e.StringChoice) != len(e.Pitches) {
		return fmt.Errorf("string= must name one string for each note, in the same order")
	}
	for i, p := range e.Pitches {
		if e.StringChoice != nil {
			s := e.StringChoice[i]
			if s < 1 || s > len(t) {
				return fmt.Errorf("there is no string %d; the tuning has %d", s, len(t))
			}
			if _, ok := t.fret(p, s); !ok {
				return fmt.Errorf("%s can't be played on string %d", p, s)
			}
		} else if !slices.ContainsFunc(t, func(open Pitch) bool { return playable(p.semitones() - open.semitones()) }) {
			return fmt.Errorf("%s is out of range for this tuning", p)
		}
	}

	var best []int
	bestCost := 0
	chosen := make([]int, 0, len(e.Pitches))
	var try func()
	try = func() {
		i := len(chosen)
		if i == len(e.Pitches) {
			if cost := t.cost(e.Pitches, chosen); best == nil || cost < bestCost {
				best, bestCost = slices.Clone(chosen), cost
			}
			return
		}
		for s := 1; s <= len(t); s++ {
			if e.StringChoice != nil && s != e.StringChoice[i] ||
				slices.Contains(chosen, s) || slices.Contains(busy, s) {
				continue
			}
			if tiedFrom != nil && e.StringChoice == nil && tiedFrom.Strings != nil {
				if j := slices.Index(tiedFrom.Pitches, e.Pitches[i]); j >= 0 && tiedFrom.Strings[j] != s {
					continue
				}
			}
			if _, ok := t.fret(e.Pitches[i], s); ok {
				chosen = append(chosen, s)
				try()
				chosen = chosen[:i]
			}
		}
	}
	try()
	if best == nil {
		return fmt.Errorf("%s can't be played together with this tuning; "+
			"two notes would need the same string", pitchNames(e.Pitches))
	}
	e.Strings = best
	return nil
}

func playable(fret int) bool { return fret >= 0 && fret <= maxFret }

// fret returns where a pitch is on a string, and whether it is there at all.
func (t Tuning) fret(p Pitch, string int) (int, bool) {
	fret := p.semitones() - t[len(t)-string].semitones()
	return fret, playable(fret)
}

func (t Tuning) cost(pitches []Pitch, strings []int) int {
	lowest, highest, sum := maxFret, 0, 0
	for i, p := range pitches {
		fret, _ := t.fret(p, strings[i])
		sum += fret
		if fret > 0 { // an open string needs no finger
			lowest, highest = min(lowest, fret), max(highest, fret)
		}
	}
	return max(0, highest-lowest)*1000 + sum
}

func pitchNames(pitches []Pitch) string {
	var names []string
	for _, p := range pitches {
		names = append(names, p.String())
	}
	return strings.Join(names, ", ")
}

// addTab turns a part's one staff into tablature, or adds tablature below it.
func (p *Part) addTab(found *problems) {
	s := p.Staves[0]
	p.tuning.placeOnStrings(s, found)
	// Sounding pitch and a clef that sounds an octave lower say the same as a
	// transposition, and tablature can't have one.
	p.Instrument.Transpose = Interval{}
	if p.Linked {
		s.Clef = cmp.Or(s.Clef, tabDefaults[p.Instrument.Kind].clef)
		p.Staves = append(p.Staves, tabStaff(s, p.tuning))
		return
	}
	s.Tab = p.tuning
	p.rejectClefs(found)
}

// rejectStrings reports notes that name a string in a part without tablature.
func (p *Part) rejectStrings(found *problems) {
	p.eachEvent(func(where string, e *Event) {
		if e.StringChoice != nil {
			found.add("%s: string= needs 'tab' in the part", where)
		}
	})
}

func (p *Part) eachEvent(f func(where string, e *Event)) {
	for _, s := range p.Staves {
		for m, voices := range s.Measures {
			for _, events := range voices {
				for i := range events {
					f(fmt.Sprintf("%s, measure %d", s.where, m+1), &events[i])
				}
			}
		}
	}
}

// rejectClefs reports clef changes in a part that has only tablature.
func (p *Part) rejectClefs(found *problems) {
	p.eachEvent(func(where string, e *Event) {
		if e.Clef != "" {
			found.add("%s: tablature has no clef changes", where)
		}
	})
}

// tabStaff returns the tablature that goes with a standard staff: the same
// notes, without the markings that the standard staff already shows.
func tabStaff(s *Staff, t Tuning) *Staff {
	tab := s.only(nil)
	tab.Tab = t
	return tab
}

// only returns a staff with the same notes, and only some kinds of marking.
func (s *Staff) only(kinds map[string]bool) *Staff {
	copied := &Staff{where: s.where}
	for _, voices := range s.Measures {
		var measure [][]Event
		for _, events := range voices {
			var notes []Event
			for _, e := range events {
				notes = append(notes, e.only(kinds))
			}
			measure = append(measure, notes)
		}
		copied.Measures = append(copied.Measures, measure)
	}
	return copied
}

// only returns the same note with only some kinds of marking.
func (e *Event) only(kinds map[string]bool) Event {
	n := Event{Pitches: e.Pitches, Length: e.Length, WholeMeasure: e.WholeMeasure,
		NoteType: e.NoteType, Dots: e.Dots, Tuplet: e.Tuplet, Tied: e.Tied, Grace: e.Grace, Strings: e.Strings}
	if kinds["slur"] {
		n.SlurOpen, n.SlurClose = e.SlurOpen, e.SlurClose
	}
	if kinds["dynamic"] {
		n.Dynamic, n.Hairpin, n.HairpinEnd = e.Dynamic, e.Hairpin, e.HairpinEnd
	}
	if kinds["articulation"] {
		n.Articulations = e.Articulations
	}
	if kinds["clef"] {
		n.Clef = e.Clef
	}
	if kinds["lyric"] {
		n.Lyric = e.Lyric
	}
	if kinds["text"] {
		n.Text = e.Text
	}
	if kinds["finger"] {
		n.Finger = e.Finger
	}
	if kinds["fermata"] {
		n.Fermata = e.Fermata
	}
	if kinds["figures"] {
		n.Figures = e.Figures
	}
	return n
}

// kinds names the kinds of marking on a note, as only takes them.
func (e *Event) kinds() map[string]bool {
	return map[string]bool{
		"slur":         e.SlurOpen || e.SlurClose,
		"dynamic":      e.Dynamic != "" || e.Hairpin != "",
		"articulation": e.Articulations != nil,
		"clef":         e.Clef != "",
		"lyric":        e.Lyric != "",
		"text":         e.Text != "",
		"finger":       e.Finger != "",
		"fermata":      e.Fermata,
		"figures":      e.Figures != nil,
	}
}
