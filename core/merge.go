package core

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// staffEdit puts measures that MuseScore wrote afresh into the staff they are
// for. What the notation expresses comes from the new ones. Everything else in
// the old ones stays, at the same time in the measure or on the same note.
type staffEdit struct {
	old, new *staffMusic
	changed  map[int]bool // measures to replace, from 0
	rebuilt  map[int]bool // those and the ones that hold the other end of something

	partners map[*piece]*piece // from a new note to the old one it leaves in place
	dropped  map[*node]bool    // old elements that must go
	lost     []string
}

func newStaffEdit(old, new *staffMusic) *staffEdit {
	return &staffEdit{old: old, new: new, changed: map[int]bool{}, partners: map[*piece]*piece{}, dropped: map[*node]bool{}}
}

func (e *staffEdit) changes() ([]change, error) {
	rebuild, err := e.measuresToRebuild()
	if err != nil {
		return nil, err
	}
	e.rebuilt = rebuild
	kept := map[*piece]bool{}
	for i, m := range e.old.measures {
		if rebuild[i] {
			e.pairNotes(m, e.new.measures[i], kept)
		}
	}
	e.dropBrokenSpans(rebuild, kept)
	var changes []change
	for i, m := range e.old.measures {
		if rebuild[i] {
			changes = append(changes, e.rebuild(m, e.new.measures[i])...)
		} else {
			changes = append(changes, e.dropFrom(m)...)
		}
	}
	return changes, nil
}

// measuresToRebuild adds the measures that hold the other end of a tie, slur
// or hairpin that changes, or the clef change just before a barline.
func (e *staffEdit) measuresToRebuild() (map[int]bool, error) {
	rebuild := map[int]bool{}
	for i := range e.changed {
		rebuild[i] = true
	}
	labels := func(s *staffMusic) map[string]bool {
		found := map[string]bool{}
		for _, label := range s.shown {
			found[label] = true
		}
		return found
	}
	inOld, inNew := labels(e.old), labels(e.new)
	for _, s := range []*staffMusic{e.old, e.new} {
		for _, h := range s.halves {
			label, shown := s.shown[h.node]
			if shown && h.other != nil && e.changed[h.measure.number-1] && !(inOld[label] && inNew[label]) {
				rebuild[h.other.measure.number-1] = true
			}
		}
	}
	for i := range e.changed {
		if i > 0 && e.old.clefAt(i-1, false) != e.new.clefAt(i-1, false) {
			if e.old.measures[i-1].trouble != "" {
				return nil, scoreErrorf("measure %d: the clef change belongs just before the barline, but measure %d can't be edited: %s",
					i+1, i, e.old.measures[i-1].trouble)
			}
			rebuild[i-1] = true
		}
		if i+1 < len(e.old.measures) && e.old.clefAt(i+1, true) != "" {
			rebuild[i+1] = true
		}
	}
	return rebuild, nil
}

// clefAt returns the clef change at the start or the end of a measure that the
// notation expresses.
func (s *staffMusic) clefAt(measure int, start bool) string {
	m := s.measures[measure]
	at := m.length
	if start {
		at = 0
	}
	for _, p := range m.voices[0].pieces {
		if p.node != nil && p.node.name == "Clef" && p.at == at {
			if label := s.shown[p.node]; label != "" {
				return label
			}
		}
	}
	return ""
}

// pairNotes finds the notes and rests that stay as they are, apart from their
// markings.
func (e *staffEdit) pairNotes(old, new *measureMusic, kept map[*piece]bool) {
	for v := range min(len(old.voices), len(new.voices)) {
		for _, p := range new.voices[v].pieces {
			for _, q := range old.voices[v].pieces {
				if p.event != nil && q.event != nil && p.at == q.at && p.length == q.length &&
					!kept[q] && e.partners[p] == nil && p.event.sameNote(q.event) {
					e.partners[p], kept[q] = q, true
				}
			}
		}
	}
	for _, v := range old.voices {
		for _, q := range v.pieces {
			if q.event == nil || kept[q] {
				continue
			}
			if names := e.old.unexpressed(q); names != nil {
				e.lost = append(e.lost, fmt.Sprintf("measure %d: %s", old.number, strings.Join(slices.Compact(names), ", ")))
			}
		}
	}
}

// dropBrokenSpans drops both halves of lines between notes, such as a
// glissando, when one of the notes goes.
func (e *staffEdit) dropBrokenSpans(rebuild map[int]bool, kept map[*piece]bool) {
	goes := func(h *spanHalf) bool {
		return h.piece.event != nil && rebuild[h.measure.number-1] && !kept[h.piece]
	}
	for _, h := range e.old.halves {
		if _, shown := e.old.shown[h.node]; !shown && h.other != nil && (goes(h) || goes(h.other)) {
			e.dropped[h.node] = true
		}
	}
}

// dropFrom removes dropped elements from a measure that otherwise stays.
func (e *staffEdit) dropFrom(m *measureMusic) []change {
	var changes []change
	var look func(n *node)
	look = func(n *node) {
		if e.dropped[n] {
			changes = append(changes, change{n.start, n.end, ""})
			return
		}
		for _, k := range n.kids {
			look(k)
		}
	}
	look(m.node)
	return changes
}

func (e *staffEdit) rebuild(old, new *measureMusic) []change {
	var texts []string
	for v := range max(len(old.voices), len(new.voices)) {
		var a, b *voiceMusic
		if v < len(old.voices) {
			a = old.voices[v]
		}
		if v < len(new.voices) {
			b = new.voices[v]
		}
		texts = append(texts, e.voice(a, b))
	}
	for len(texts) > 1 && texts[len(texts)-1] == "" {
		texts = texts[:len(texts)-1]
	}
	const margin = "\n        "
	var changes []change
	at := old.node.end - len("</Measure>")
	for _, v := range old.voices {
		if v.node != nil {
			at = v.node.end
		}
	}
	extra := ""
	for i := range max(len(texts), len(old.voices)) {
		text := ""
		if i < len(texts) {
			text = "<voice>" + texts[i] + margin + "  </voice>"
		}
		if i < len(old.voices) && old.voices[i].node != nil {
			changes = append(changes, change{old.voices[i].node.start, old.voices[i].node.end, text})
		} else if text != "" {
			extra += margin + text
		}
	}
	if extra != "" {
		changes = append(changes, change{at, at, extra})
	}
	return changes
}

// voiceMark is something in a voice that takes no time itself.
type voiceMark struct {
	name, text string
	at         Ticks
}

// voice writes the elements of a voice: the new notes with the new marks, and
// the old marks that the notation doesn't express. Either can be nil.
func (e *staffEdit) voice(oldVoice, newVoice *voiceMusic) string {
	var marks []voiceMark
	var notes []*piece // with the starts and ends of tuplets
	if oldVoice != nil {
		for _, p := range oldVoice.pieces {
			if p.node == nil || p.event != nil || p.node.name == "Tuplet" || p.node.name == "endTuplet" {
				continue
			}
			if _, shown := e.old.shown[p.node]; !shown && !e.dropped[p.node] {
				marks = append(marks, voiceMark{p.node.name, e.old.file.raw(p.node), p.at})
			}
		}
	}
	if newVoice != nil {
		for _, p := range newVoice.pieces {
			if p.event != nil || p.node.name == "Tuplet" || p.node.name == "endTuplet" {
				notes = append(notes, p)
				continue
			}
			label, shown := e.new.shown[p.node]
			if !shown {
				continue
			}
			// A new one replaces an old one that the notation couldn't express.
			if slices.Contains([]string{"Dynamic", "Fermata", "Clef", "FiguredBass"}, p.node.name) {
				marks = slices.DeleteFunc(marks, func(m voiceMark) bool { return m.name == p.node.name && m.at == p.at })
			}
			marks = append(marks, voiceMark{p.node.name, e.sameOr(oldVoice, p, label), p.at})
		}
	}
	slices.SortStableFunc(marks, func(a, b voiceMark) int { return cmp.Or(int(a.at-b.at), a.rank()-b.rank()) })

	var out strings.Builder
	var at Ticks
	const margin = "\n          "
	move := func(by Ticks) {
		if by != 0 {
			out.WriteString(margin + "<location><fractions>" + formatFraction(by) + "</fractions></location>")
		}
	}
	// flush writes the marks up to a time. Those from inside a note come after
	// it, with a step back and forth again.
	flush := func(until Ticks) {
		for len(marks) > 0 && marks[0].at <= until {
			back := marks[0].at - at
			move(back)
			for len(marks) > 0 && marks[0].at == at+back {
				out.WriteString(margin + marks[0].text)
				marks = marks[1:]
			}
			move(-back)
		}
	}
	for _, p := range notes {
		if p.node == nil || p.node.name != "endTuplet" {
			flush(at)
		}
		old := e.partners[p]
		switch {
		case p.node == nil, old != nil && old.node == nil: // stays a gap
			if !p.event.WholeMeasure {
				move(p.length)
			}
		case p.node.name == "Tuplet":
			out.WriteString(margin + e.sameOr(oldVoice, p, e.new.shown[p.node]))
		case p.event == nil:
			out.WriteString(margin + e.new.file.raw(p.node))
		case old != nil:
			out.WriteString(margin + e.merge(old.node, p.node))
		default:
			out.WriteString(margin + e.merge(nil, p.node))
		}
		if p.event != nil && !(p.event.WholeMeasure && (p.node == nil || old != nil && old.node == nil)) {
			at += p.length
		}
	}
	if len(marks) > 0 {
		flush(marks[len(marks)-1].at)
	}
	return out.String()
}

// rank puts marks at the same time in the order that MuseScore does.
func (m voiceMark) rank() int {
	switch m.name {
	case "Clef":
		return 0
	case "KeySig", "TimeSig", "Ambitus", "BarLine":
		return 1
	}
	return 2
}

// sameOr returns the old element that means the same as a new piece, which may
// have settings of its own, or else the new one.
func (e *staffEdit) sameOr(old *voiceMusic, p *piece, label string) string {
	if old != nil {
		for _, q := range old.pieces {
			if q.node != nil && q.at == p.at && q.node.name == p.node.name && e.old.shown[q.node] == label {
				return e.old.file.raw(q.node)
			}
		}
	}
	return e.new.file.raw(p.node)
}

// merge writes a note, chord or rest. The old one, if any, has the same
// pitches and rhythm, and passes on what the notation doesn't express.
func (e *staffEdit) merge(old, new *node) string {
	var extras []*node       // of the old one
	used := map[*node]bool{} // old elements that stay in place of a new one
	if old != nil {
		for _, k := range old.kids {
			_, shown := e.old.shown[k]
			basic := slices.Contains(basicElements, k.name) && !(k.name == "Accidental" && k.value("role") == "1")
			if !shown && !basic && k.name != "Note" && k.name != "lid" && !e.dropped[k] {
				extras = append(extras, k)
			}
		}
	}
	var out strings.Builder
	out.WriteString("<" + new.name + ">")
	// Links are counted in order, so this one comes before those inside.
	if id := old.child("lid"); id != nil {
		out.WriteString("\n" + e.old.file.raw(id))
	}
	writeExtras := func() {
		for _, k := range extras {
			out.WriteString("\n" + e.old.file.raw(k))
		}
		extras = nil
	}
	has := func(name string) bool {
		return slices.ContainsFunc(extras, func(k *node) bool { return k.name == name && name != "Spanner" })
	}
	skip := map[string]bool{}
	for _, k := range new.kids {
		skip[k.name] = skip[k.name] || !e.isShown(k) && has(k.name)
	}
	notes := 0
	for _, k := range new.kids {
		if k.name == "Note" || k.name == "pitch" {
			writeExtras()
		}
		if skip[k.name] && !e.isShown(k) {
			continue
		}
		if k.name == "Note" {
			var same *node
			if old != nil {
				same = old.all("Note")[notes]
			}
			notes++
			out.WriteString("\n" + e.merge(same, k))
			continue
		}
		text := e.new.file.raw(k)
		if label, shown := e.new.shown[k]; shown && old != nil {
			for _, q := range old.kids {
				if !used[q] && q.name == k.name && e.old.shown[q] == label {
					text = e.old.file.raw(q)
					used[q] = true
					break
				}
			}
		}
		out.WriteString("\n" + text)
		if k.name == "tpc" && e.old.transpose != e.new.transpose {
			fmt.Fprintf(&out, "\n<tpc2>%d</tpc2>", writtenTPC(new.number("tpc"), e.old.transpose))
		}
	}
	writeExtras()
	out.WriteString("\n</" + new.name + ">")
	return out.String()
}

func (e *staffEdit) isShown(k *node) bool {
	_, shown := e.new.shown[k]
	return shown
}

// writtenTPC is MuseScore's number for the printed name of a note, given the
// one for its sounding name.
func writtenTPC(tpc int, t Interval) int {
	written := tpc - 7*t[1] + 12*t[0]
	for written > 33 {
		written -= 12
	}
	for written < -1 {
		written += 12
	}
	return written
}
