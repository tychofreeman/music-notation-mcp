package core

import (
	"fmt"
	"slices"
	"strings"
)

// MeasuresResult says what adding or removing measures did.
type MeasuresResult struct {
	Path           string
	Added, Removed int
	First          int      // the first measure that is new or gone, from 1
	Measures       int      // how many the score has now
	Lost           []string // what went or changed along with them
}

// Summary describes the change in a few lines.
func (r *MeasuresResult) Summary() string {
	n, what := r.Added, "Added"
	if r.Removed > 0 {
		n, what = r.Removed, "Removed"
	}
	where := fmt.Sprintf("measure %d", r.First)
	if n > 1 {
		where = fmt.Sprintf("measures %d to %d", r.First, r.First+n-1)
	}
	text := fmt.Sprintf("Wrote %s. %s %s in every part. The score now has %d measures.", r.Path, what, where, r.Measures)
	if r.Added > 0 {
		text += " The new ones are empty; an edit can fill them."
	}
	if r.Lost != nil {
		text += "\nThese are gone too:\n  " + strings.Join(r.Lost, "\n  ")
	}
	return text
}

// AddMeasures puts empty measures into every part of a score, after the
// measure with that number, or at the start for 0. Lines that cross the place
// grow. Like EditPart, it writes to out and leaves everything else alone.
func AddMeasures(path string, after, count int, out string, force bool) (*MeasuresResult, error) {
	if count < 1 {
		return nil, scoreErrorf("add at least one measure")
	}
	r := &MeasuresResult{Path: out, Added: count, First: after + 1}
	return r, changeScore(path, out, force, func(f *scoreFile) (*scoreFile, error) {
		return f.changeMeasures(r, func(e *measureEdit) error {
			if after < 0 || after > len(e.measures) {
				return scoreErrorf("can't add measures after measure %d; the score has %d measures", after, len(e.measures))
			}
			e.add(after, count)
			return nil
		})
	})
}

// RemoveMeasures takes measures out of every part of a score, from first to
// last. The key, time, clef and tempo that they set stay in force, and lines
// that lead out of them get shorter.
func RemoveMeasures(path string, first, last int, out string, force bool) (*MeasuresResult, error) {
	r := &MeasuresResult{Path: out, Removed: last - first + 1, First: first}
	return r, changeScore(path, out, force, func(f *scoreFile) (*scoreFile, error) {
		return f.changeMeasures(r, func(e *measureEdit) error {
			switch {
			case first < 1 || last < first || last > len(e.measures):
				return scoreErrorf("there are no measures %d to %d; the score has %d measures", first, last, len(e.measures))
			case first == 1 && last == len(e.measures):
				return scoreErrorf("that would remove every measure of the score")
			}
			return e.remove(first-1, last)
		})
	})
}

// changeMeasures makes the same change to every staff, in the score and in its
// separate parts, and links the new measures.
func (f *scoreFile) changeMeasures(r *MeasuresResult, apply func(e *measureEdit) error) (*scoreFile, error) {
	var changes []change
	var before []*staffMusic
	if err := f.eachStaff(func(i int, p *scorePart, s *staffMusic) error {
		if before != nil && len(s.measures) != len(before[0].measures) {
			return scoreErrorf("the staves of this score don't all have the same number of measures")
		}
		before = append(before, s)
		e := &measureEdit{staffMusic: s, starts: map[spot]string{}, ends: map[spot]string{}}
		if err := apply(e); err != nil {
			return err
		}
		changes = append(changes, e.finish()...)
		for _, text := range e.lost {
			if text.note {
				text.what = p.name + ": " + text.what
			}
			if i == 0 && !slices.Contains(r.Lost, text.what) {
				r.Lost = append(r.Lost, text.what)
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	changed, err := f.changed(changes)
	if err != nil {
		return nil, err
	}

	// Read it all back, to be sure that the other measures are as they were.
	n := 0
	err = changed.eachStaff(func(_ int, p *scorePart, s *staffMusic) error {
		want := slices.Clone(before[n].measures)
		n++
		if r.Added > 0 {
			want = slices.Insert(want, r.First-1, make([]*measureMusic, r.Added)...)
		} else {
			want = slices.Delete(want, r.First-1, r.First-1+r.Removed)
		}
		if r.Measures = len(s.measures); r.Measures != len(want) {
			return scoreErrorf("the score would have got %d measures instead of %d, so nothing was written", r.Measures, len(want))
		}
		for i, m := range s.measures {
			old := &measureMusic{length: m.length, voices: []*voiceMusic{{pieces: []*piece{{event: &Event{WholeMeasure: true}}}}}}
			if want[i] != nil {
				old = want[i]
			}
			untied := func(m *measureMusic) string { return strings.ReplaceAll(m.notes(), "~", "") }
			if m.length != old.length || m.trouble != old.trouble || untied(m) != untied(old) {
				return scoreErrorf("measure %d of %s would have become %q, so nothing was written", i+1, p.name, m.text())
			}
		}
		return nil
	})
	if err != nil || r.Added == 0 {
		return changed, err
	}
	var groups [][]*staffCopy
	for _, p := range changed.parts() {
		for i, n := range p.staves {
			if n.attr("id") != fmt.Sprint(linkedStaff(n, true)) {
				continue // it comes with another one
			}
			copies, err := changed.copies(p, i+1)
			if err != nil {
				return nil, err
			}
			groups = append(groups, copies)
		}
	}
	added := map[int]bool{}
	for i := range r.Added {
		added[r.First-1+i] = true
	}
	return changed.joinCopies(groups, added)
}

// eachStaff reads every staff of the score and its separate parts. The score
// itself has number 0.
func (f *scoreFile) eachStaff(visit func(score int, p *scorePart, s *staffMusic) error) error {
	for i, score := range f.scores() {
		for _, p := range score.parts() {
			for j := range p.staves {
				s, err := score.readMusic(p, j+1)
				if err != nil {
					return err
				}
				if err := visit(i, p, s); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// measureEdit adds measures to a staff, or removes some.
type measureEdit struct {
	*staffMusic
	changes      []change
	starts, ends map[spot]string // elements to put in at either end of a voice
	lost         []loss
}

type spot struct{ measure, voice int }

type loss struct {
	what string
	note bool // it was between notes of this part, rather than in the whole score
}

// settings stay in force from where they are, in the order MuseScore has them.
var settings = []string{"Clef", "KeySig", "TimeSig", "Tempo"}

const (
	inStaff = "\n      "
	inVoice = "\n          "
)

func (e *measureEdit) raw(n *node) string { return e.file.raw(n) }

// drop takes an element out.
func (e *measureEdit) drop(n *node) { e.changes = append(e.changes, e.file.remove(n)) }

func (e *measureEdit) lose(note bool, format string, args ...any) {
	e.lost = append(e.lost, loss{fmt.Sprintf(format, args...), note})
}

// find returns the elements with a name in the first voice of a measure.
func (e *measureEdit) find(measure int, name string, fits func(p *piece) bool) []*piece {
	var found []*piece
	for _, p := range e.measures[measure].voices[0].pieces {
		if p.node != nil && p.node.name == name && fits(p) {
			found = append(found, p)
		}
	}
	return found
}

func atStart(p *piece) bool    { return p.at == 0 }
func anywhere(p *piece) bool   { return true }
func isFinalBar(p *piece) bool { return p.node.value("subtype") == "end" }

// add puts in empty measures after a number of measures.
func (e *measureEdit) add(after, count int) {
	time := Time{4, 4}
	for _, info := range e.info[:max(after, 1)] {
		if info.Time != nil {
			time = *info.Time
		}
	}
	first, last := map[int]string{}, "" // by voice: what goes before the rests, and after
	if after == 0 {
		for _, name := range settings {
			for _, p := range e.find(0, name, atStart) {
				first[0] += inVoice + e.raw(p.node)
				e.drop(p.node)
			}
		}
	}
	if after == len(e.measures) {
		for _, p := range e.find(after-1, "BarLine", isFinalBar) {
			last = inVoice + e.raw(p.node)
			e.drop(p.node)
		}
	}
	for _, h := range e.halves {
		here, there := h.measure.number-1, h.to
		if (here < after) == (there < after) {
			continue
		}
		atBar := h.piece.event == nil && (h.starts && h.target == e.startOf(after) || !h.starts && h.time == e.startOf(after))
		switch {
		case atBar && h.starts: // its end moves to the first new measure
		case atBar:
			first[h.voice] += inVoice + e.raw(h.node)
			e.drop(h.node)
		case h.kind == "Tie":
			e.drop(h.node)
			e.loseLine(h)
		case h.starts:
			e.setDistance(h, there+count-here)
		default:
			e.setDistance(h, there-here-count)
		}
	}
	if after < len(e.measures) && e.repeatsMeasure(after) {
		e.lose(true, "what measure %d repeated: the measure before it is now an empty one", after+1+count)
	}

	text := ""
	for i := range count {
		rest := inVoice + "<Rest>" + inVoice + "  <durationType>measure</durationType>" +
			inVoice + "  <duration>" + formatFraction(time.length()) + "</duration>" + inVoice + "  </Rest>"
		voices := []string{rest}
		if i == 0 {
			voices[0] = first[0] + rest
			for v := 1; v < maxVoices; v++ {
				voices = append(voices, first[v])
			}
		}
		if i == count-1 {
			voices[0] += last
		}
		text += inStaff + "<Measure>"
		for len(voices) > 1 && voices[len(voices)-1] == "" {
			voices = voices[:len(voices)-1]
		}
		for _, v := range voices {
			text += inStaff + "  <voice>" + v + inStaff + "    </voice>"
		}
		text += inStaff + "  </Measure>"
	}
	if after == 0 {
		at := len(strings.TrimRight(string(e.file.mscx[:e.measures[0].node.start]), " \n\r\t"))
		e.changes = append(e.changes, change{at, at, text})
	} else {
		at := e.measures[after-1].node.end
		e.changes = append(e.changes, change{at, at, text})
	}
}

// startOf returns when a measure starts, or when the score ends for the number
// after the last one.
func (e *measureEdit) startOf(measure int) Ticks {
	if measure == len(e.measures) {
		last := e.measures[measure-1]
		return last.start + last.length
	}
	return e.measures[measure].start
}

func (e *measureEdit) repeatsMeasure(measure int) bool {
	return len(e.find(measure, "RepeatMeasure", anywhere)) > 0
}

func (e *measureEdit) loseLine(h *spanHalf) {
	from, to := h.measure.number, h.to+1
	e.lose(true, "the %s from measure %d to %d", lineName(h.kind), min(from, to), max(from, to))
}

func lineName(kind string) string {
	if name := elementNames[kind]; name != "" {
		return name
	}
	return "line"
}

// remove takes out the measures from a up to but not including b.
func (e *measureEdit) remove(a, b int) error {
	n, isLast := b-a, b == len(e.measures)
	for _, m := range e.measures[a:b] {
		if !isLast && slices.ContainsFunc(m.voices[0].pieces, func(p *piece) bool { return p.node != nil && p.node.name == "InstrumentChange" }) {
			return scoreErrorf("measure %d has an instrument change, which musetool can't remove yet", m.number)
		}
		e.drop(m.node)
		e.mention(m, e.startOf(b))
	}
	e.keepSettings(a, b)
	if isLast {
		for _, bar := range e.find(b-1, "BarLine", isFinalBar) {
			for _, old := range e.find(a-1, "BarLine", anywhere) {
				e.drop(old.node)
			}
			e.ends[spot{a - 1, 0}] += inVoice + e.raw(bar.node)
		}
	} else if a > 0 && e.repeatsMeasure(b) {
		e.lose(true, "what measure %d repeated: the measure before it is now another one", b+1-n)
	}

	// Lines keep what is left of them. An end that goes moves to the barline
	// between what stays, which is at the start of measure b, or else at the
	// end of measure a-1.
	barMeasure, barAt := b, Ticks(0)
	if isLast {
		barMeasure, barAt = a-1, e.measures[a-1].length
	}
	new := func(measure int) int { // the number a measure gets
		if measure >= b {
			return measure - n
		}
		return measure
	}
	for _, h := range e.halves {
		here, there := h.measure.number-1, h.to
		hereGoes, thereGoes := here >= a && here < b, there >= a && there < b
		onNotes := h.piece.event != nil
		distance := func(fromMeasure int, from Ticks, toMeasure int, to Ticks) string {
			return h.location(new(toMeasure)-new(fromMeasure), to-from, e.file)
		}
		switch {
		case hereGoes && thereGoes:
		case !hereGoes && !thereGoes:
			if (here < a) != (there < a) {
				e.setDistance(h, new(there)-new(here))
			}
		case onNotes && !hereGoes:
			e.drop(h.node)
			e.loseLine(h)
		case onNotes:
		case !hereGoes && h.time == e.startOf(b): // nothing is left of it
			e.drop(h.node)
		case hereGoes && h.target == e.startOf(b):
		case !hereGoes:
			where := h.where()
			e.changes = append(e.changes, change{where.start, where.end, distance(here, h.piece.at, barMeasure, barAt)})
		default:
			otherAt := h.target - e.startOf(there)
			where := h.where()
			raw := e.raw(h.node)
			moved := raw[:where.start-h.node.start] + distance(barMeasure, barAt, there, otherAt) + raw[where.end-h.node.start:]
			at := spot{barMeasure, h.voice}
			if isLast {
				e.ends[at] += inVoice + moved
			} else {
				e.starts[at] += inVoice + moved
			}
		}
	}
	return nil
}

// mention lists what a removed measure says about the whole score. Before is
// when the measures after the removed ones start.
func (e *measureEdit) mention(m *measureMusic, before Ticks) {
	for _, p := range m.voices[0].pieces {
		if p.node != nil && p.node.name == "RehearsalMark" {
			e.lose(false, "rehearsal mark %s in measure %d", plainText(p.node.child("text")), m.number)
		}
	}
	for _, h := range e.halves {
		if h.kind == "Volta" && h.starts && h.measure == m && h.target <= before {
			e.lose(false, "%s in measure %d", elementNames["Volta"], m.number)
		}
	}
	for _, k := range m.node.kids {
		if name := map[string]string{"startRepeat": "start repeat", "endRepeat": "end repeat",
			"Jump": "jump", "Marker": "segno or coda sign"}[k.name]; name != "" {
			e.lose(false, "%s in measure %d", name, m.number)
		}
	}
}

// keepSettings moves the last key, time, clef and tempo of the removed
// measures to what follows, unless nothing would change there.
func (e *measureEdit) keepSettings(a, b int) {
	if b == len(e.measures) {
		return
	}
	for _, name := range settings {
		at := spot{b, 0}
		put := e.starts
		var before, last *piece
		for i := range b {
			for _, p := range e.find(i, name, anywhere) {
				if i >= a {
					last = p
				} else if name != "Clef" || i < a-1 || p.at < e.measures[i].length {
					before = p
				}
			}
		}
		if last == nil || len(e.find(b, name, atStart)) > 0 {
			continue
		}
		if name == "Clef" && a > 0 { // a clef for a new measure sits before the barline
			at, put = spot{a - 1, 0}, e.ends
			for _, old := range e.find(a-1, name, func(p *piece) bool { return p.at == e.measures[a-1].length }) {
				e.drop(old.node)
			}
		}
		if before == nil || setting(before.node) != setting(last.node) {
			put[at] += inVoice + e.raw(last.node)
		}
	}
}

// setting says what a clef, key, time or tempo sets, for comparing two.
func setting(n *node) string {
	var values []string
	for _, name := range []string{"transposingClefType", "accidental", "sigN", "sigD", "tempo"} {
		values = append(values, n.value(name))
	}
	return strings.Join(values, " ")
}

// where returns the element that says how far off the other end is.
func (h *spanHalf) where() *node {
	if h.starts {
		return h.node.child("next", "location")
	}
	return h.node.child("prev", "location")
}

// location writes how far off the other end is: a number of measures, and then
// how much further or less far into the measure.
func (h *spanHalf) location(measures int, further Ticks, f *scoreFile) string {
	const margin = "\n                "
	text := "<location>"
	for _, k := range h.where().kids { // such as the staff, if it is another one
		if k.name != "measures" && k.name != "fractions" {
			text += margin + f.raw(k)
		}
	}
	if measures != 0 {
		text += fmt.Sprintf("%s<measures>%d</measures>", margin, measures)
	}
	if further != 0 {
		text += margin + "<fractions>" + formatFraction(further) + "</fractions>"
	}
	return text + margin + "</location>"
}

func (e *measureEdit) setDistance(h *spanHalf, measures int) {
	where := h.where()
	further, _ := parseFraction(where.value("fractions"))
	e.changes = append(e.changes, change{where.start, where.end, h.location(measures, further, e.file)})
}

// finish returns all the changes.
func (e *measureEdit) finish() []change {
	for i, m := range e.measures {
		missing := ""
		for v := range maxVoices {
			at := spot{i, v}
			if e.starts[at] == "" && e.ends[at] == "" {
				if v >= len(m.voices) || m.voices[v].node == nil {
					missing += inStaff + "  <voice>" + inStaff + "    </voice>"
				}
				continue
			}
			text := e.starts[at]
			var voice *voiceMusic
			if v < len(m.voices) && m.voices[v].node != nil {
				voice = m.voices[v]
			}
			if voice == nil {
				if e.ends[at] != "" {
					text += inVoice + "<location><fractions>" + formatFraction(m.length) + "</fractions></location>" + e.ends[at]
				}
				end := m.node.end - len("</Measure>")
				e.changes = append(e.changes, change{end, end, missing + inStaff + "  <voice>" + text + inStaff + "    </voice>"})
				missing = ""
				continue
			}
			raw := e.raw(voice.node)
			if !strings.HasSuffix(raw, "</voice>") {
				e.changes = append(e.changes, change{voice.node.start, voice.node.end, "<voice>" + text + e.ends[at] + "</voice>"})
				continue
			}
			start := voice.node.start + strings.Index(raw, ">") + 1
			end := voice.node.start + len(strings.TrimRight(strings.TrimSuffix(raw, "</voice>"), " \n\r\t"))
			if text != "" {
				e.changes = append(e.changes, change{start, start, text})
			}
			if after := e.ends[at]; after != "" {
				if voice.end != m.length {
					after = inVoice + "<location><fractions>" + formatFraction(m.length-voice.end) + "</fractions></location>" + after
				}
				e.changes = append(e.changes, change{end, end, after})
			}
		}
	}
	return e.changes
}
