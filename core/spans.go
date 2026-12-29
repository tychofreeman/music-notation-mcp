package core

import "fmt"

// spanHalf is one end of something that joins two places, such as a tie or a
// hairpin. MuseScore writes an element at each end, saying how far off the
// other is.
type spanHalf struct {
	kind         string
	node         *node // the Spanner element
	measure      *measureMusic
	voice        int
	piece        *piece
	note         *node // the note a tie is on
	starts       bool
	time, target Ticks // this end and the other, from the beginning of the score
	to           int   // the measure that the other end is in, from 0
	other        *spanHalf
}

// pairSpans finds both halves of every span.
func (s *staffMusic) pairSpans() {
	for _, m := range s.measures {
		for voice, v := range m.voices {
			for _, p := range v.pieces {
				if p.node == nil {
					continue
				}
				if p.node.name == "Spanner" {
					s.addHalf(m, voice, p, p.node, nil)
				}
				for _, k := range p.node.all("Spanner") {
					s.addHalf(m, voice, p, k, nil)
				}
				for _, note := range p.node.all("Note") {
					for _, k := range note.all("Spanner") {
						s.addHalf(m, voice, p, k, note)
					}
				}
			}
		}
	}
	for _, a := range s.halves {
		for _, b := range s.halves {
			if a.other == nil && b.other == nil && a.starts && !b.starts && a.kind == b.kind &&
				a.target == b.time && b.target == a.time && a.samePitch(b) {
				a.other, b.other = b, a
			}
		}
	}
}

func (h *spanHalf) samePitch(b *spanHalf) bool {
	return h.kind != "Tie" || h.note != nil && b.note != nil && h.note.value("pitch") == b.note.value("pitch")
}

func (s *staffMusic) addHalf(m *measureMusic, voice int, p *piece, n, note *node) {
	h := &spanHalf{kind: n.attr("type"), node: n, measure: m, voice: voice, piece: p, note: note, time: m.start + p.at}
	where := n.child("prev", "location")
	if next := n.child("next", "location"); next != nil {
		where, h.starts = next, true
	}
	if where == nil {
		return
	}
	// The distance is a number of measures, then a stretch within the measure.
	i := m.number - 1 + where.number("measures")
	if i < 0 || i > len(s.measures) {
		return
	}
	last := s.measures[len(s.measures)-1]
	start := last.start + last.length
	if i < len(s.measures) {
		start = s.measures[i].start
	}
	move, _ := parseFraction(where.value("fractions"))
	h.to, h.target = i, start+p.at+move
	s.halves = append(s.halves, h)
}

// show marks both halves as something the notation expresses.
func (s *staffMusic) show(h *spanHalf, what string) {
	label := fmt.Sprintf("%s %s %d %d %d", h.kind, what, h.voice, h.time, h.other.time)
	s.shown[h.node], s.shown[h.other.node] = label, label
}

// spans returns the first halves of one kind that have both ends in the same
// voice, in measures that the notation can express.
func (s *staffMusic) spans(kind string) []*spanHalf {
	var found []*spanHalf
	for _, h := range s.halves {
		if h.kind == kind && h.starts && h.other != nil && h.voice == h.other.voice &&
			h.measure.trouble == "" && h.other.measure.trouble == "" {
			found = append(found, h)
		}
	}
	return found
}

func (s *staffMusic) showTies() {
	for _, h := range s.spans("Tie") {
		if h.piece.event.Grace == "" && s.eventAt(h.voice, h.time+h.piece.length) == h.other.piece {
			h.piece.event.Tied = true
			s.show(h, h.note.value("pitch"))
		}
	}
	// The notation ties every note that the next chord shares.
	for _, h := range s.spans("Tie") {
		if !h.piece.event.Tied {
			continue
		}
		tied := map[string]bool{}
		for _, note := range h.piece.node.all("Note") {
			for _, k := range note.all("Spanner") {
				if _, ok := s.shown[k]; ok && k.child("next") != nil {
					tied[note.value("pitch")] = true
				}
			}
		}
		for _, note := range h.piece.node.all("Note") {
			for _, next := range h.other.piece.node.all("Note") {
				if pitch := note.value("pitch"); pitch == next.value("pitch") && !tied[pitch] {
					h.measure.inexact = []string{"only some notes of a chord are tied"}
				}
			}
		}
	}
}

func (s *staffMusic) showSlurs() {
	ends := map[int]*piece{} // by voice: where the last slur ended
	for _, h := range s.spans("Slur") {
		from, to := h.piece, h.other.piece
		if from.event == nil || to.event == nil || from.event.isRest() || to.event.isRest() || from.order >= to.order {
			continue
		}
		if last := ends[h.voice]; last != nil && from.order <= last.order {
			continue // the notation has one slur at a time
		}
		from.event.SlurOpen, to.event.SlurClose = true, true
		ends[h.voice] = to
		s.show(h, "")
	}
}

func (s *staffMusic) showHairpins() {
	ends := map[int]Ticks{} // by voice: where the last hairpin ended
	for _, h := range s.spans("HairPin") {
		kind := map[string]string{"0": "<", "1": ">"}[h.node.value("HairPin", "subtype")]
		from, until := s.eventAt(h.voice, h.time), h.other.time
		if kind == "" || from == nil || until <= h.time || h.time < ends[h.voice] || s.dynamicBetween(h) {
			continue
		}
		if next := s.eventAt(h.voice, until); next == nil || next.event.Dynamic == "" {
			last := s.eventEndingAt(h.voice, until)
			if last == nil {
				continue
			}
			last.event.HairpinEnd = true
		}
		from.event.Hairpin = kind
		ends[h.voice] = until
		s.show(h, kind)
	}
}

// dynamicBetween reports whether a dynamic falls inside a hairpin, where the
// notation would end it.
func (s *staffMusic) dynamicBetween(h *spanHalf) bool {
	for _, m := range s.measures {
		if h.voice >= len(m.voices) {
			continue
		}
		for _, p := range m.voices[h.voice].pieces {
			if time := m.start + p.at; p.event != nil && p.event.Dynamic != "" && time > h.time && time < h.other.time {
				return true
			}
		}
	}
	return false
}
