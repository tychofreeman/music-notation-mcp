package core

import "slices"

// The planning step works out everything about a note that depends on other
// notes, such as where a tie or hairpin ends, so that writing MusicXML is a
// single pass from left to right.

type plannedNote struct {
	*Event
	start, length Ticks // within the measure
	written       []plannedPitch
	slur          string // "start", "stop" or empty
	tuplet        string // "start", "stop" or empty
	hairpinStops  bool   // the open hairpin ends just after this note
}

type plannedPitch struct {
	Pitch              // as printed, after transposing
	accidental         *int
	tieStart, tieStops bool
}

// planStaff returns the staff's notes as [measure][voice][note].
func planStaff(s *Staff, measures []Measure, transpose Interval) [][][]*plannedNote {
	plan := make([][][]*plannedNote, len(s.Measures))
	voices := map[int]*voicePlan{}
	key := 0
	for i, voiceEvents := range s.Measures {
		if measures[i].Key != nil {
			key = measures[i].Key.Fifths
		}
		for v, events := range voiceEvents {
			if voices[v] == nil {
				voices[v] = &voicePlan{}
			}
			notes := voices[v].measure(events, measures[i].Length)
			for _, n := range notes {
				for j := range n.written {
					n.written[j].Pitch = writtenPitch(n.Pitches[j], transpose, key)
				}
			}
			plan[i] = append(plan[i], notes)
		}
		addAccidentals(plan[i], writtenKey(key, transpose))
	}
	return plan
}

// voicePlan follows one voice from measure to measure.
type voicePlan struct {
	last    *plannedNote // the last note or rest that wasn't a grace note
	hairpin bool
}

func (v *voicePlan) measure(events []Event, length Ticks) []*plannedNote {
	var notes []*plannedNote
	var at Ticks
	for i := range events {
		e := &events[i]
		n := &plannedNote{Event: e, start: at, length: e.Length, written: make([]plannedPitch, len(e.Pitches))}
		notes = append(notes, n)
		if e.WholeMeasure {
			n.length = length
		}
		if e.SlurOpen && !e.SlurClose {
			n.slur = "start"
		} else if e.SlurClose && !e.SlurOpen {
			n.slur = "stop"
		}
		if e.Grace != "" {
			continue
		}
		if v.last != nil && v.last.Tied {
			for j, p := range v.last.Pitches {
				if k := slices.Index(e.Pitches, p); k >= 0 {
					v.last.written[j].tieStart = true
					n.written[k].tieStops = true
				}
			}
		}
		if v.hairpin && (e.Dynamic != "" || e.Hairpin != "") {
			v.last.hairpinStops = true
			v.hairpin = false
		}
		if e.Hairpin != "" {
			v.hairpin = true
		}
		if e.HairpinEnd && v.hairpin {
			n.hairpinStops = true
			v.hairpin = false
		}
		at += e.Length
		v.last = n
	}
	groupTriplets(notes)
	return notes
}

// groupTriplets marks where each triplet bracket starts and stops. A group is
// as long as three of its first note, or longer if that would end off the beat.
func groupTriplets(notes []*plannedNote) {
	var first, last *plannedNote
	var run Ticks
	stop := func() {
		if last != nil && last != first {
			first.tuplet, last.tuplet = "start", "stop"
		}
		first, last, run = nil, nil, 0
	}
	for _, n := range notes {
		if n.Grace != "" {
			continue
		}
		if !n.Triplet {
			stop()
			continue
		}
		if first == nil {
			first = n
		}
		last = n
		run += n.length
		if run >= 3*first.length && completesTriplet(run) {
			stop()
		}
	}
	stop()
}

// writtenKey is the key signature a transposing instrument reads.
func writtenKey(fifths int, t Interval) int {
	fifths, _ = transposeKey(fifths, t)
	return fifths
}

// transposeKey also returns how many steps to respell notes by, for keys that
// would otherwise need more than 7 sharps or flats: G# major becomes A-flat.
func transposeKey(fifths int, t Interval) (written, respell int) {
	steps, semitones := -t[0], -t[1]
	written = fifths + 7*semitones - 12*steps
	switch {
	case written > 7:
		return written - 12, 1
	case written < -7:
		return written + 12, -1
	}
	return written, 0
}

func writtenPitch(p Pitch, t Interval, key int) Pitch {
	_, respell := transposeKey(key, t)
	if t == (Interval{}) {
		return p
	}
	step := p.Octave*7 + p.Step - t[0] + respell
	out := pitchAt(step, p.semitones()-t[1])
	for out.Alter > 2 {
		step++
		out = pitchAt(step, p.semitones()-t[1])
	}
	for out.Alter < -2 {
		step--
		out = pitchAt(step, p.semitones()-t[1])
	}
	return out
}

var naturals = [7]int{0, 2, 4, 5, 7, 9, 11} // semitones above C

func (p Pitch) semitones() int { return 12*p.Octave + naturals[p.Step] + p.Alter }

// pitchAt spells a sound on the given staff step, counted from C0.
func pitchAt(step, semitones int) Pitch {
	octave := step / 7
	if step%7 < 0 {
		octave--
	}
	p := Pitch{Step: step - 7*octave, Octave: octave}
	p.Alter = semitones - p.semitones()
	return p
}

// addAccidentals finds the notes in a measure that need one printed.
func addAccidentals(voices [][]*plannedNote, key int) {
	var signature [7]int
	for i := range key { // sharps
		signature[[]int{3, 0, 4, 1, 5, 2, 6}[i]] = 1
	}
	for i := range -key { // flats
		signature[[]int{6, 2, 5, 1, 4, 0, 3}[i]] = -1
	}
	notes := slices.Concat(voices...)
	slices.SortStableFunc(notes, func(a, b *plannedNote) int { return int(a.start - b.start) })
	current := map[[2]int]int{} // by step and octave
	for _, n := range notes {
		for i := range n.written {
			p := &n.written[i]
			if p.Drum != "" {
				continue
			}
			place := [2]int{p.Step, p.Octave}
			alter, changed := current[place]
			if !changed {
				alter = signature[p.Step]
			}
			if p.Alter != alter && !p.tieStops {
				p.accidental = &p.Alter
				current[place] = p.Alter
			}
		}
	}
}
