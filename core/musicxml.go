package core

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

var (
	// How loudly MuseScore plays each dynamic, as a percentage of forte.
	loudness = map[string]int{
		"ppp": 19, "pp": 31, "p": 44, "mp": 57, "mf": 69, "f": 88, "ff": 107, "fff": 114,
		"sf": 107, "sfz": 88, "fp": 95,
	}
	accidentalNames = map[int]string{
		-2: "flat-flat", -1: "flat", 0: "natural", 1: "sharp", 2: "double-sharp",
	}
	barlineStyles   = map[string]string{"double": "light-light", "final": "light-heavy"}
	articulationXML = []struct{ marking, group, element string }{
		{"stacc", "articulations", "staccato"},
		{"ten", "articulations", "tenuto"},
		{"acc", "articulations", "accent"},
		{"marc", "articulations", "strong-accent"},
		{"up", "technical", "up-bow"},
		{"down", "technical", "down-bow"},
	}
	clefXML = map[string]struct {
		sign         string
		line, octave int
	}{
		"treble": {"G", 2, 0}, "bass": {"F", 4, 0}, "alto": {"C", 3, 0},
		"tenor": {"C", 4, 0}, "treble8vb": {"G", 2, -1}, "bass8vb": {"F", 4, -1},
		"percussion": {"percussion", 2, 0}, "tab": {"TAB", 5, 0},
	}
)

// MusicXML writes the score in the format MuseScore imports. Stems and beams
// are left out, so that MuseScore lays them out itself.
func (s *Score) MusicXML() []byte {
	w := &xmlWriter{}
	w.buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE score-partwise PUBLIC "-//Recordare//DTD MusicXML 4.0 Partwise//EN" "http://www.musicxml.org/dtds/partwise.dtd">
`)
	w.open("score-partwise", "version", "4.0")
	w.open("work")
	w.leaf("work-title", s.Title)
	w.close()
	w.leaf("movement-title", s.Title)
	w.open("identification")
	w.leaf("creator", s.Composer, "type", "composer")
	w.open("encoding")
	w.leaf("software", "musetool")
	w.close()
	w.close()

	w.open("part-list")
	for i, p := range s.Parts {
		writePartInfo(w, i, p)
	}
	w.close()
	for i, p := range s.Parts {
		pw := &partWriter{xmlWriter: w, score: s, part: p, index: i}
		for _, staff := range p.Staves {
			pw.staves = append(pw.staves, planStaff(staff, s.Measures, p.Instrument.Transpose))
		}
		w.open("part", "id", partID(i))
		for m := range s.Measures {
			pw.measure(m)
		}
		w.close()
	}
	w.close()
	return w.buf.Bytes()
}

func partID(i int) string { return fmt.Sprintf("P%d", i+1) }

func drumID(part int, drum string) string { return partID(part) + "-" + drum }

func writePartInfo(w *xmlWriter, i int, p Part) {
	in := p.Instrument
	id := partID(i)
	w.open("score-part", "id", id)
	w.leaf("part-name", p.Name)
	if in.Abbreviation != "" {
		w.leaf("part-abbreviation", in.Abbreviation)
	}
	if p.Drums {
		kit := drumsIn(p)
		for _, d := range kit {
			w.open("score-instrument", "id", drumID(i, d.name))
			w.leaf("instrument-name", d.title)
			w.close()
		}
		for _, d := range kit {
			w.open("midi-instrument", "id", drumID(i, d.name))
			w.number("midi-channel", 10)
			w.number("midi-program", 1)
			w.number("midi-unpitched", d.midi+1) // MusicXML counts from 1
			w.close()
		}
		w.close()
		return
	}
	w.open("score-instrument", "id", id+"-I1")
	w.leaf("instrument-name", in.Name)
	w.close()
	if in.Program > 0 || in.Drum {
		channel := i%15 + 1 // MIDI has 16, and keeps channel 10 for drums
		if channel >= 10 {
			channel++
		}
		if in.Drum {
			channel = 10
		}
		w.open("midi-instrument", "id", id+"-I1")
		w.number("midi-channel", channel)
		if in.Program > 0 {
			w.number("midi-program", in.Program)
		}
		if in.DrumPitch > 0 {
			w.number("midi-unpitched", in.DrumPitch)
		}
		w.close()
	}
	w.close()
}

// partWriter writes one part, measure by measure.
type partWriter struct {
	*xmlWriter
	score  *Score
	part   Part
	index  int                  // from 0; the top part carries tempos, rehearsal marks and endings
	staves [][][][]*plannedNote // [staff][measure][voice][note]

	slurs, hairpins spanNumbers
}

func (w *partWriter) measure(m int) {
	info := &w.score.Measures[m]
	number := m + 1
	if w.score.HasPickup {
		number = m
	}
	w.open("measure", "number", strconv.Itoa(number))
	if w.index == 0 && m > 0 && w.score.Measures[m-1].LineBreak {
		w.leaf("print", "", "new-system", "yes")
	}
	w.leftBarline(m)
	w.attributes(m)
	if w.index == 0 {
		w.tempo(m)
		if info.Rehearsal != "" {
			w.above(1, func() { w.leaf("rehearsal", info.Rehearsal) })
		}
	}
	w.chords(m)
	started := false
	for s, staff := range w.staves {
		for v, notes := range staff[m] {
			if started {
				w.open("backup")
				w.number("duration", int(info.Length))
				w.close()
			}
			started = true
			for i, n := range notes {
				w.note(n, s+1, v+1, m > 0 && i == 0)
			}
		}
		// By convention a clef change at a barline is printed before it.
		if m+1 < len(staff) {
			if clef := staff[m+1][0][0].Clef; clef != "" {
				w.open("attributes")
				w.clef(clef, s+1)
				w.close()
			}
		}
	}
	w.rightBarline(m)
	w.close()
}

func (w *partWriter) leftBarline(m int) {
	var ending *Ending
	for i, e := range w.score.Endings {
		if w.index == 0 && e.First == m+1 {
			ending = &w.score.Endings[i]
		}
	}
	repeat := w.score.Measures[m].RepeatStart
	if ending == nil && !repeat {
		return
	}
	w.open("barline", "location", "left")
	if ending != nil {
		w.leaf("ending", "", "number", ending.label(), "type", "start")
	}
	if repeat {
		w.leaf("repeat", "", "direction", "forward")
	}
	w.close()
}

func (w *partWriter) rightBarline(m int) {
	info := w.score.Measures[m]
	repeat := info.RepeatEnd
	var ending *Ending
	for i, e := range w.score.Endings {
		if e.Last != m+1 {
			continue
		}
		repeat = repeat || e.Repeat
		if w.index == 0 {
			ending = &w.score.Endings[i]
		}
	}
	style := barlineStyles[info.Barline]
	if style == "" && m == len(w.score.Measures)-1 {
		style = barlineStyles["final"]
	}
	if repeat {
		style = "" // the repeat sign brings its own
	}
	if style == "" && !repeat && ending == nil {
		return
	}
	w.open("barline", "location", "right")
	if style != "" {
		w.leaf("bar-style", style)
	}
	if ending != nil {
		w.leaf("ending", "", "number", ending.label(), "type", "stop")
	}
	if repeat {
		w.leaf("repeat", "", "direction", "backward")
	}
	w.close()
}

func (e Ending) label() string {
	return strings.Trim(strings.ReplaceAll(fmt.Sprint(e.Numbers), " ", ","), "[]")
}

func (w *partWriter) attributes(m int) {
	info := w.score.Measures[m]
	if m > 0 && info.Key == nil && info.Time == nil {
		return
	}
	transpose := w.part.Instrument.Transpose
	w.open("attributes")
	if m == 0 {
		w.number("divisions", int(Quarter))
	}
	if info.Key != nil {
		w.open("key")
		w.number("fifths", writtenKey(info.Key.Fifths, transpose))
		w.leaf("mode", info.Key.Mode)
		w.close()
	}
	if info.Time != nil {
		w.open("time")
		w.number("beats", info.Time.Beats)
		w.number("beat-type", info.Time.BeatType)
		w.close()
	}
	if m == 0 {
		if len(w.staves) > 1 {
			w.number("staves", len(w.staves))
		}
		for i, s := range w.part.Staves {
			switch {
			case w.part.Drums:
				w.clef("percussion", i+1)
			case s.Tab != nil:
				w.clef("tab", i+1)
			case s.Clef != "":
				w.clef(s.Clef, i+1)
			}
		}
		for i, s := range w.part.Staves {
			if s.Tab != nil {
				w.tuning(s.Tab, i+1)
			}
		}
		if transpose != (Interval{}) {
			octaves := transpose[1] / 12
			w.open("transpose")
			w.number("diatonic", transpose[0]-7*octaves)
			w.number("chromatic", transpose[1]-12*octaves)
			if octaves != 0 {
				w.number("octave-change", octaves)
			}
			w.close()
		}
	}
	w.close()
}

func (w *partWriter) tuning(t Tuning, staff int) {
	w.open("staff-details", "number", strconv.Itoa(staff))
	w.number("staff-lines", len(t))
	for i, p := range t {
		w.open("staff-tuning", "line", strconv.Itoa(i+1))
		w.leaf("tuning-step", string("CDEFGAB"[p.Step]))
		if p.Alter != 0 {
			w.number("tuning-alter", p.Alter)
		}
		w.number("tuning-octave", p.Octave)
		w.close()
	}
	w.close()
}

func (w *partWriter) clef(name string, staff int) {
	c := clefXML[name]
	if len(w.staves) > 1 {
		w.open("clef", "number", strconv.Itoa(staff))
	} else {
		w.open("clef")
	}
	w.leaf("sign", c.sign)
	w.number("line", c.line)
	if c.octave != 0 {
		w.number("clef-octave-change", c.octave)
	}
	w.close()
}

// tempo writes a tempo, its words or both as one mark. Words alone come with
// the tempo in force, because MuseScore takes them for plain text without one.
func (w *partWriter) tempo(m int) {
	info := w.score.Measures[m]
	if info.Tempo == 0 && info.TempoText == "" {
		return
	}
	inForce := float64(usualTempo)
	for _, before := range w.score.Measures[:m+1] {
		if before.Tempo > 0 {
			inForce = before.Tempo
		}
	}
	bpm := strconv.FormatFloat(inForce, 'f', -1, 64)
	w.above(1, func() {
		if info.TempoText != "" && info.Tempo > 0 {
			w.leaf("words", info.TempoText+" ", "font-weight", "bold")
			w.close()
			w.open("direction-type")
		} else if info.TempoText != "" {
			w.leaf("words", info.TempoText, "font-weight", "bold")
		}
		if info.Tempo > 0 {
			w.open("metronome")
			w.leaf("beat-unit", "quarter")
			w.leaf("per-minute", bpm)
			w.close()
		}
	}, "tempo", bpm)
}

// chords writes the chord symbols of a measure, before its notes. MuseScore
// takes their names from the text.
func (w *partWriter) chords(m int) {
	key := 0
	for _, info := range w.score.Measures[:m+1] {
		if info.Key != nil {
			key = info.Key.Fifths
		}
	}
	note := func(name string, p *Pitch) {
		written := writtenPitch(*p, w.part.Instrument.Transpose, key)
		w.open(name)
		w.leaf(name+"-step", string("CDEFGAB"[written.Step]))
		if written.Alter != 0 {
			w.number(name+"-alter", written.Alter)
		}
		w.close()
	}
	for i, staff := range w.part.Staves {
		for _, c := range staff.Chords[m] {
			w.open("harmony")
			switch {
			case c.Root == nil:
				w.leaf("kind", "none", "text", c.Kind)
			case c.Kind == "":
				note("root", c.Root)
				w.leaf("kind", "major")
			default:
				note("root", c.Root)
				w.leaf("kind", "other", "text", c.Kind)
			}
			if c.Bass != nil {
				note("bass", c.Bass)
			}
			if c.At > 0 {
				w.number("offset", int(c.At))
			}
			w.staff(i + 1)
			w.close()
		}
	}
}

// direction writes a mark that sits between notes. Sound attributes say how
// the mark changes playback.
func (w *partWriter) direction(staff int, mark func(), sound ...string) {
	w.open("direction")
	w.directionBody(mark, staff, sound)
}

// directionBody writes what is inside a direction, and closes it.
func (w *partWriter) directionBody(mark func(), staff int, sound []string) {
	w.open("direction-type")
	mark()
	w.close()
	w.staff(staff)
	if sound != nil {
		w.leaf("sound", "", sound...)
	}
	w.close()
}

func (w *partWriter) staff(number int) {
	if len(w.staves) > 1 {
		w.number("staff", number)
	}
}

// note writes a note, chord or rest with the marks around it. An opening clef
// change was already written before the barline.
func (w *partWriter) note(n *plannedNote, staff, voice int, clefWritten bool) {
	who := [2]int{staff, voice}
	if n.Clef != "" && !clefWritten {
		w.open("attributes")
		w.clef(n.Clef, staff)
		w.close()
	}
	if n.Dynamic != "" {
		w.direction(staff, func() {
			w.open("dynamics")
			w.leaf(n.Dynamic, "")
			w.close()
		}, "dynamics", strconv.Itoa(loudness[n.Dynamic]))
	}
	if n.Text != "" {
		w.above(staff, func() { w.leaf("words", n.Text) })
	}
	if n.Hairpin != "" {
		kind := map[string]string{"<": "crescendo", ">": "diminuendo"}[n.Hairpin]
		number := w.hairpins.start(who)
		w.direction(staff, func() { w.leaf("wedge", "", "type", kind, "number", number) })
	}

	w.figures(n)
	if n.isRest() {
		w.noteElement(n, nil, 0, who)
	}
	for i := range n.written {
		w.noteElement(n, &n.written[i], i, who)
	}

	if n.hairpinStops {
		number := w.hairpins.stop(who)
		w.direction(staff, func() { w.leaf("wedge", "", "type", "stop", "number", number) })
	}
}

// noteElement writes a rest, or one note of a chord. MusicXML fixes the order
// of everything in it.
func (w *partWriter) noteElement(n *plannedNote, p *plannedPitch, index int, who [2]int) {
	w.open("note")
	if n.Grace != "" {
		slash := "no"
		if n.Grace == "grace" {
			slash = "yes"
		}
		w.leaf("grace", "", "slash", slash)
	}
	if index > 0 {
		w.leaf("chord", "")
	}
	switch {
	case n.WholeMeasure:
		w.leaf("rest", "", "measure", "yes")
	case p == nil:
		w.leaf("rest", "")
	case p.Drum != "":
		w.open("unpitched")
		w.leaf("display-step", string("CDEFGAB"[p.Step]))
		w.number("display-octave", p.Octave)
		w.close()
	default:
		w.open("pitch")
		w.leaf("step", string("CDEFGAB"[p.Step]))
		if p.Alter != 0 {
			w.number("alter", p.Alter)
		}
		w.number("octave", p.Octave)
		w.close()
	}
	if n.Grace == "" {
		w.number("duration", int(n.length))
	}
	if p != nil && p.tieStops {
		w.leaf("tie", "", "type", "stop")
	}
	if p != nil && p.tieStart {
		w.leaf("tie", "", "type", "start")
	}
	if p != nil && p.Drum != "" {
		w.leaf("instrument", "", "id", drumID(w.index, p.Drum))
	}
	// Each staff has its own block of voices, as in MuseScore.
	w.number("voice", (who[0]-1)*maxVoices+who[1])
	if !n.WholeMeasure {
		w.leaf("type", n.NoteType)
	}
	for range n.Dots {
		w.leaf("dot", "")
	}
	if p != nil && p.accidental != nil {
		w.leaf("accidental", accidentalNames[*p.accidental])
	}
	if n.Tuplet != (Tuplet{}) {
		w.open("time-modification")
		w.number("actual-notes", n.Tuplet.Actual)
		w.number("normal-notes", n.Tuplet.Normal)
		if n.tupletUnit != n.NoteType {
			w.leaf("normal-type", n.tupletUnit)
		}
		w.close()
	}
	if p != nil && p.Drum != "" {
		// Hands go up and feet down, wherever the drum is on the staff.
		w.leaf("stem", []string{"up", "down"}[(who[1]-1)%2])
		if head := findDrum(p.Drum).head; head != "" {
			w.leaf("notehead", head)
		}
	}
	w.staff(who[0])
	w.notations(n, p, index, who)
	if n.Lyric != "" && index == 0 {
		w.open("lyric", "number", "1")
		w.leaf("syllabic", "single")
		w.leaf("text", n.Lyric)
		w.close()
	}
	w.close()
}

func (w *partWriter) notations(n *plannedNote, p *plannedPitch, index int, who [2]int) {
	w.openOptional("notations")
	defer w.close()
	if p != nil && p.tieStops {
		w.leaf("tied", "", "type", "stop")
	}
	if p != nil && p.tieStart {
		w.leaf("tied", "", "type", "start")
	}
	if tab := w.part.Staves[who[0]-1].Tab; tab != nil && p != nil {
		fret, _ := tab.fret(n.Pitches[index], n.Strings[index])
		w.open("technical")
		w.number("string", n.Strings[index])
		w.number("fret", fret)
		w.close()
	}
	if index > 0 { // the rest belongs to the chord, not to each note
		return
	}
	switch n.slur {
	case "start":
		w.leaf("slur", "", "type", "start", "number", w.slurs.start(who))
	case "stop":
		w.leaf("slur", "", "type", "stop", "number", w.slurs.stop(who))
	}
	if n.tuplet != "" {
		w.leaf("tuplet", "", "type", n.tuplet, "number", "1")
	}
	for _, group := range []string{"articulations", "technical"} {
		w.openOptional(group)
		for _, marking := range n.Articulations {
			for _, a := range articulationXML {
				if a.marking == marking && a.group == group {
					w.leaf(a.element, "")
				}
			}
		}
		if group == "technical" && n.Finger != "" {
			w.leaf("fingering", n.Finger)
		}
		w.close()
	}
	if n.Fermata {
		w.leaf("fermata", "", "type", "upright")
	}
}

// above writes a direction above the staff. MuseScore 3.6 takes one without a
// placement to be below it.
func (w *partWriter) above(staff int, mark func(), sound ...string) {
	w.open("direction", "placement", "above")
	w.directionBody(mark, staff, sound)
}

// spanNumbers hands out the numbers that tell overlapping slurs, or hairpins,
// apart. Each voice has at most one open.
type spanNumbers struct{ open map[[2]int]int }

func (s *spanNumbers) start(who [2]int) string {
	if s.open == nil {
		s.open = map[[2]int]int{}
	}
	used := map[int]bool{}
	for _, n := range s.open {
		used[n] = true
	}
	n := 1
	for used[n] {
		n++
	}
	s.open[who] = n
	return strconv.Itoa(n)
}

func (s *spanNumbers) stop(who [2]int) string {
	n := s.open[who]
	delete(s.open, who)
	return strconv.Itoa(n)
}

// xmlWriter writes indented XML. Attributes are name, value pairs.
type xmlWriter struct {
	buf     bytes.Buffer
	elems   []string
	pending []string // elements to write only if something goes inside them
}

func (w *xmlWriter) open(name string, attrs ...string) {
	w.startLine()
	w.tag(name, attrs)
	w.buf.WriteString(">\n")
	w.elems = append(w.elems, name)
}

// openOptional opens an element that is left out if it ends up empty.
func (w *xmlWriter) openOptional(name string) { w.pending = append(w.pending, name) }

func (w *xmlWriter) close() {
	if n := len(w.pending); n > 0 {
		w.pending = w.pending[:n-1]
		return
	}
	name := w.elems[len(w.elems)-1]
	w.elems = w.elems[:len(w.elems)-1]
	w.startLine()
	fmt.Fprintf(&w.buf, "</%s>\n", name)
}

func (w *xmlWriter) leaf(name, text string, attrs ...string) {
	w.startLine()
	w.tag(name, attrs)
	if text == "" {
		w.buf.WriteString("/>\n")
		return
	}
	w.buf.WriteByte('>')
	xml.EscapeText(&w.buf, []byte(text))
	fmt.Fprintf(&w.buf, "</%s>\n", name)
}

func (w *xmlWriter) number(name string, n int) { w.leaf(name, strconv.Itoa(n)) }

func (w *xmlWriter) startLine() {
	pending := w.pending
	w.pending = nil
	for _, name := range pending {
		w.open(name)
	}
	w.buf.WriteString(strings.Repeat("  ", len(w.elems)))
}

func (w *xmlWriter) tag(name string, attrs []string) {
	w.buf.WriteString("<" + name)
	for i := 0; i+1 < len(attrs); i += 2 {
		fmt.Fprintf(&w.buf, ` %s="`, attrs[i])
		xml.EscapeText(&w.buf, []byte(attrs[i+1]))
		w.buf.WriteByte('"')
	}
}
