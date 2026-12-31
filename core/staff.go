package core

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// staffMusic is one staff of an existing score, as events and as the elements
// they came from.
type staffMusic struct {
	file      *scoreFile
	node      *node // the Staff element that holds the music
	drums     bool
	transpose Interval
	clef      string // the opening clef, if the notation has a name for it
	tab       bool   // it is tablature
	tuning    Tuning // of the tablature that shows these notes, here or on a linked staff

	info     []Measure // the lengths, keys and times
	time     Time      // while reading: the time signature so far
	pieces   int       // while reading: how many there have been
	measures []*measureMusic
	halves   []*spanHalf

	// shown has a label for every element that the notation expresses. Elements
	// with the same label in the same place mean the same.
	shown map[*node]string
}

type measureMusic struct {
	node          *node
	number        int   // from 1
	start, length Ticks // start counts from the beginning of the score
	voices        []*voiceMusic
	trouble       string   // why the notation can't express it, or empty
	inexact       []string // what the notation gets slightly wrong
}

type voiceMusic struct {
	node   *node // nil if the file has nothing for this voice
	pieces []*piece
	end    Ticks // where the file has got to after the last piece
}

// piece is an element of a voice, or a gap where rests were deleted.
type piece struct {
	node       *node // nil for a gap
	at, length Ticks // within the measure
	event      *Event
	order      int // rises through a voice, from measure to measure
}

var (
	// valueLengths includes lengths that the notation has no letter for.
	valueLengths = map[string]Ticks{"long": 16 * Quarter, "breve": 8 * Quarter, "whole": 4 * Quarter,
		"half": 2 * Quarter, "quarter": Quarter, "eighth": Quarter / 2, "16th": Quarter / 4,
		"32nd": Quarter / 8, "64th": Quarter / 16, "128th": Quarter / 32}
	graceElements = map[string]string{"acciaccatura": "grace", "appoggiatura": "appog",
		"grace4": "appog", "grace16": "appog", "grace32": "appog"}
	articulationElements = map[string]string{
		"articStaccatoAbove": "stacc", "articStaccatoBelow": "stacc",
		"articTenutoAbove": "ten", "articTenutoBelow": "ten",
		"articAccentAbove": "acc", "articAccentBelow": "acc",
		"articMarcatoAbove": "marc", "articMarcatoBelow": "marc",
		"stringsUpBow": "up", "stringsDownBow": "down",
	}
	clefElements = map[string]string{"G": "treble", "F": "bass", "C3": "alto", "C4": "tenor",
		"G8vb": "treble8vb", "F8vb": "bass8vb"}
	figurePrefixCodes = []string{"", "bb", "b", "n", "#", "##"}
	figureSuffixCodes = map[string]string{"": "", "0": "", "6": "+", "8": "/"}

	// basicElements say which notes these are. An edit always writes them anew.
	basicElements = []string{"durationType", "dots", "duration", "pitch", "tpc", "tpc2", "Accidental",
		"acciaccatura", "appoggiatura", "grace4", "grace16", "grace32", "fret", "string"}
	// layoutElements only change how something looks, which isn't worth a mention.
	layoutElements = []string{"StemDirection", "BeamMode", "Stem", "Hook", "StemSlash", "Beam", "offset",
		"NoteDot", "mirror", "dotPosition", "linked", "linkedMain", "lid", "eid", "noStem", "small", "track",
		"Clef", "KeySig", "TimeSig", "BarLine", "Tuplet", "endTuplet", "Ambitus"}
	elementNames = map[string]string{"Harmony": "chord symbol", "HairPin": "hairpin", "Tie": "tie",
		"Slur": "slur", "Volta": "first or second ending", "Ottava": "octave line (8va)", "Pedal": "pedal line",
		"TextLine": "text line", "Trill": "trill line", "Tremolo": "tremolo", "Lyrics": "lyrics",
		"RehearsalMark": "rehearsal mark", "Tempo": "tempo", "StaffText": "text", "SystemText": "text",
		"Articulation": "articulation or ornament", "Fermata": "fermata", "head": "notehead shape",
		"visible": "hidden note", "Fingering": "fingering", "Dynamic": "dynamic", "FiguredBass": "figured bass",
		"FretDiagram": "chord diagram", "Glissando": "glissando", "InstrumentChange": "instrument change"}
)

// readMusic reads one staff of a part. Staves count from 1 within the part.
func (f *scoreFile) readMusic(p *scorePart, staff int) (*staffMusic, error) {
	music, err := f.music(p, staff)
	if err != nil {
		return nil, err
	}
	s := &staffMusic{file: f, node: music, drums: p.drums, transpose: p.transpose, shown: map[*node]string{}, time: Time{4, 4}}
	if isTab(p.staves[staff-1]) {
		s.tab, s.tuning = true, p.tuning
	}
	for _, n := range music.all("Measure") {
		if n.child("multiMeasureRest") == nil { // that one stands for other measures
			s.readMeasure(n)
		}
	}
	s.readClefs()
	s.pairSpans()
	s.showTies()
	s.showSlurs()
	s.showHairpins()
	if s.tab {
		s.showStrings()
	}
	return s, nil
}

func (s *staffMusic) readMeasure(n *node) {
	m := &measureMusic{node: n, number: len(s.measures) + 1}
	info := Measure{}
	if m.number == 1 {
		info.Key, info.Time = &Key{s.concertKey(0), "major"}, &Time{4, 4}
	} else {
		last := s.measures[len(s.measures)-1]
		m.start = last.start + last.length
	}
	if v := n.child("voice"); v != nil {
		if k := v.child("KeySig"); k != nil {
			info.Key = &Key{s.concertKey(k.number("accidental")), cmp.Or(k.value("mode"), "major")}
		}
		if t := v.child("TimeSig"); t != nil && t.number("sigN") > 0 && t.number("sigD") > 0 {
			s.time = Time{t.number("sigN"), t.number("sigD")}
			info.Time = &Time{s.time.Beats, s.time.BeatType}
		}
	}
	info.Length = s.time.length()
	if length, ok := parseFraction(n.attr("len")); ok {
		info.Length = length
	}
	s.info = append(s.info, info)
	m.length = info.Length
	s.measures = append(s.measures, m)

	used := 0
	for i, v := range n.all("voice") {
		m.voices = append(m.voices, s.readVoice(m, v))
		if len(m.voices[i].events()) > 0 {
			used = i + 1
		}
	}
	if len(m.voices) == 0 {
		m.voices = []*voiceMusic{{}}
	}
	for _, v := range m.voices[:max(used, 1)] {
		if len(v.events()) == 0 { // the notation needs something in it
			v.pieces = append(v.pieces, &piece{length: m.length, event: &Event{WholeMeasure: true}})
		}
	}
	m.check(s.drums)
}

// concertKey turns the key signature on the page into the sounding one.
func (s *staffMusic) concertKey(written int) int {
	if s.file.concertPitch() {
		return written
	}
	fifths := written + 7*s.transpose[1] - 12*s.transpose[0]
	for fifths > 7 {
		fifths -= 12
	}
	for fifths < -7 {
		fifths += 12
	}
	return fifths
}

// parseFraction reads a part of a whole note, such as 3/8.
func parseFraction(text string) (Ticks, bool) {
	top, bottom, _ := strings.Cut(text, "/")
	n, err := strconv.Atoi(top)
	d, err2 := strconv.Atoi(bottom)
	if err != nil || err2 != nil || d == 0 {
		return 0, false
	}
	return Ticks(n) * 4 * Quarter / Ticks(d), true
}

func formatFraction(t Ticks) string {
	a, b := max(t, -t), 4*Quarter
	for b > 0 {
		a, b = b, a%b
	}
	return fmt.Sprintf("%d/%d", t/a, 4*Quarter/a)
}

func (m *measureMusic) problem(format string, args ...any) {
	if m.trouble == "" {
		m.trouble = fmt.Sprintf(format, args...)
	}
}

func (v *voiceMusic) events() []*Event {
	var events []*Event
	for _, p := range v.pieces {
		if p.event != nil {
			events = append(events, p.event)
		}
	}
	return events
}

func (s *staffMusic) readVoice(m *measureMusic, n *node) *voiceMusic {
	v := &voiceMusic{node: n}
	var at, filled Ticks // filled is where the last note or rest ended
	var tuplets []Tuplet
	fill := func(to Ticks) {
		if filled < to && len(tuplets) > 0 {
			m.problem("a tuplet has a gap in it")
		}
		for _, letter := range []string{"w", "h", "q", "e", "s", "t"} {
			for value := noteValues[letter]; filled+value.length <= to; filled += value.length {
				v.pieces = append(v.pieces, &piece{at: filled, length: value.length, event: &Event{NoteType: value.name, Length: value.length}})
			}
		}
		if filled != to {
			m.problem("the notes don't follow each other")
		}
		filled = to
	}
	for _, k := range n.kids {
		switch k.name {
		case "location":
			move, ok := parseFraction(k.value("fractions"))
			if !ok {
				m.problem("it has a position musetool can't read")
			}
			at += move
		case "Tuplet":
			t := Tuplet{Actual: k.number("actualNotes"), Normal: k.number("normalNotes"), Unit: valueLetter(k.value("baseNote"))}
			if _, err := parseTuplet(t.String()); err != nil || t.Unit == "" || k.child("baseDots") != nil {
				m.problem("it has a tuplet the notation can't write")
			}
			if tuplets = append(tuplets, t); len(tuplets) > 1 {
				m.problem("it has a tuplet inside a tuplet")
			}
			v.pieces = append(v.pieces, &piece{node: k, at: at})
			s.shown[k] = "tuplet " + t.String()
		case "endTuplet":
			tuplets = tuplets[:max(len(tuplets)-1, 0)]
			v.pieces = append(v.pieces, &piece{node: k, at: at})
		case "Chord", "Rest", "RepeatMeasure":
			if at != filled {
				fill(at)
			}
			p := &piece{node: k, at: at, event: s.readNote(m, k)}
			for _, t := range tuplets {
				if t.Actual > 0 {
					p.event.Length = p.event.Length * Ticks(t.Normal) / Ticks(t.Actual)
				}
				p.event.Tuplet = t
			}
			p.length = p.event.Length
			if p.event.WholeMeasure {
				p.length = m.length
			}
			if p.event.Grace != "" {
				p.length, p.event.Length = 0, 0
			}
			v.pieces = append(v.pieces, p)
			at += p.length
			filled = at
		default:
			v.pieces = append(v.pieces, &piece{node: k, at: at})
		}
	}
	v.end = at
	if len(v.events()) > 0 {
		if filled < m.length {
			fill(m.length)
		} else if filled > m.length {
			m.problem("its beats don't add up")
		}
	}
	for _, p := range v.pieces {
		s.pieces++
		p.order = s.pieces
	}
	s.readMarks(v)
	return v
}

// readNote reads a chord or rest, and marks what it shows.
func (s *staffMusic) readNote(m *measureMusic, n *node) *Event {
	kind := n.value("durationType")
	e := &Event{NoteType: kind, Dots: n.number("dots"), Length: valueLengths[kind]}
	if n.name == "RepeatMeasure" {
		m.problem("it is a repeat of the measure before")
		e.Length = m.length
		return e
	}
	if kind == "measure" {
		return &Event{WholeMeasure: true}
	}
	if valueLetter(kind) == "" || e.Dots > 2 {
		m.problem("it has a note length that the notation can't write (%s, %d dots)", kind, e.Dots)
	}
	for dot, extra := 0, e.Length/2; dot < e.Dots; dot, extra = dot+1, extra/2 {
		e.Length += extra
	}
	for _, k := range n.kids {
		switch {
		case k.name == "Note":
			s.readPitch(m, e, k)
		case graceElements[k.name] != "":
			e.Grace = graceElements[k.name]
		case strings.HasPrefix(k.name, "grace") && strings.HasSuffix(k.name, "after"):
			m.problem("it has a grace note after a note")
			e.Grace = "grace"
		case k.name == "Articulation":
			if name := articulationElements[k.value("subtype")]; name != "" {
				e.Articulations = append(e.Articulations, name)
				s.shown[k] = name
			}
		case k.name == "Lyrics":
			if text := k.value("text"); e.Lyric == "" && k.number("no") == 0 && isPlain(k.child("text")) {
				e.Lyric = text
				s.shown[k] = "lyric " + text
			}
		}
	}
	slices.SortFunc(e.Articulations, func(a, b string) int {
		return slices.Index(articulations, a) - slices.Index(articulations, b)
	})
	return e
}

// isPlain reports whether a text element can be written as a marking.
func isPlain(text *node) bool {
	return text != nil && len(text.kids) == 0 && strings.TrimSpace(text.text) != "" &&
		!strings.ContainsAny(text.text, ",{}|\n")
}

func (s *staffMusic) readPitch(m *measureMusic, e *Event, n *node) {
	midi := n.number("pitch")
	if s.drums {
		i := slices.IndexFunc(drums, func(d drum) bool { return d.midi == midi })
		if i < 0 {
			m.problem("it has a drum sound the notation has no name for (MIDI %d)", midi)
			return
		}
		e.Pitches = append(e.Pitches, drums[i].note())
		return
	}
	p, ok := spelledPitch(midi, n.number("tpc"))
	if !ok {
		m.problem("it has a note the notation can't write (MIDI %d)", midi)
		return
	}
	e.Pitches = append(e.Pitches, p)
	if s.tab {
		line := n.number("string") + 1
		if line > len(s.tuning) {
			m.problem("it has a note on a string that the instrument doesn't have")
		} else if fret, ok := s.tuning.fret(p, line); !ok || fret != n.number("fret") {
			m.problem("its frets don't go with the instrument's tuning")
		}
		e.Strings = append(e.Strings, line)
	}
	for _, k := range n.all("Fingering") {
		if text := k.value("text"); len(e.Pitches) == 1 && e.Finger == "" && isPlain(k.child("text")) && strings.Trim(text, "0123456789") == "" {
			e.Finger = text
			s.shown[k] = "finger " + text
		}
	}
}

// spelledPitch names a MIDI note. MuseScore's tonal pitch class counts fifths:
// 13 is F, 14 is C, and 20 is F sharp.
func spelledPitch(midi, tpc int) (Pitch, bool) {
	p := pitchOfTPC(tpc)
	p.Octave = (midi - 12 - p.semitones()) / 12
	return p, tpc >= -1 && tpc <= 33 && p.semitones() == midi-12 && p.Octave >= 0 && p.Octave <= 9
}

// readMarks reads what is written beside the notes of a voice.
func (s *staffMusic) readMarks(v *voiceMusic) {
	for _, note := range v.pieces {
		e := note.event
		if e == nil || e.Grace != "" || e.WholeMeasure {
			continue
		}
		var figured []*piece
		for _, p := range v.pieces {
			if p.node == nil {
				continue
			}
			if p.node.name == "FiguredBass" && p.at >= note.at && p.at < note.at+note.length {
				figured = append(figured, p)
			}
			if p.at != note.at {
				continue
			}
			switch p.node.name {
			case "Dynamic":
				if name := p.node.value("subtype"); e.Dynamic == "" && slices.Contains(dynamics, name) {
					e.Dynamic = name
					s.shown[p.node] = name
				}
			case "StaffText":
				if text := p.node.value("text"); e.Text == "" && isPlain(p.node.child("text")) {
					e.Text = text
					s.shown[p.node] = "text " + text
				}
			case "Fermata":
				if !e.Fermata {
					e.Fermata = true
					s.shown[p.node] = "fermata"
				}
			}
		}
		if !e.isRest() {
			s.readFigures(note, figured)
		}
	}
}

// readFigures reads figured bass if it divides the note equally, as the
// notation does.
func (s *staffMusic) readFigures(note *piece, figured []*piece) {
	var stacks [][]Figure
	for i, p := range figured {
		if p.at != note.at+note.length*Ticks(i)/Ticks(len(figured)) {
			return
		}
		var stack []Figure
		for _, k := range p.node.all("FiguredBassItem") {
			prefix := k.number("prefix")
			suffix, known := figureSuffixCodes[k.value("suffix")]
			if !known || prefix < 0 || prefix >= len(figurePrefixCodes) || k.child("continuationLine") != nil {
				return
			}
			stack = append(stack, Figure{figurePrefixCodes[prefix], k.value("digit"), suffix})
		}
		if _, err := parseFigures(formatFigures([][]Figure{stack})); err != nil {
			return
		}
		stacks = append(stacks, stack)
	}
	for i, p := range figured {
		s.shown[p.node] = "figures " + formatFigures(stacks[i:i+1])
	}
	note.event.Figures = stacks
}

// eventAt finds the note or rest that starts at a time in a voice, leaving out
// grace notes and whole-measure rests, which take no markings.
func (s *staffMusic) eventAt(voice int, time Ticks) *piece {
	return s.findEvent(voice, func(from, _ Ticks) bool { return from == time })
}

func (s *staffMusic) eventEndingAt(voice int, time Ticks) *piece {
	return s.findEvent(voice, func(_, to Ticks) bool { return to == time })
}

func (s *staffMusic) findEvent(voice int, fits func(from, to Ticks) bool) *piece {
	for _, m := range s.measures {
		if m.trouble != "" || voice >= len(m.voices) {
			continue
		}
		for _, p := range m.voices[voice].pieces {
			if e := p.event; e != nil && e.Grace == "" && !e.WholeMeasure && fits(m.start+p.at, m.start+p.at+p.length) {
				return p
			}
		}
	}
	return nil
}

func (s *staffMusic) readClefs() {
	for i, m := range s.measures {
		for _, p := range m.voices[0].pieces {
			if p.node == nil || p.node.name != "Clef" || s.drums {
				continue
			}
			name := clefElements[p.node.value("transposingClefType")]
			if p.node.value("concertClefType") != p.node.value("transposingClefType") {
				name = ""
			}
			if i == 0 && p.at == 0 {
				s.clef = name
			} else if note := s.eventAt(0, m.start+p.at); note != nil && name != "" && note.event.Clef == "" {
				note.event.Clef = name
				s.shown[p.node] = "clef " + name
			}
		}
	}
}

// check makes sure that the notation can express the measure.
func (m *measureMusic) check(drums bool) {
	for _, v := range m.voices {
		events := v.events()
		if len(events) == 0 {
			continue
		}
		// Leave out what tuplets count, unless that would change the brackets.
		var with, without []Event
		for _, e := range events {
			with = append(with, *e)
			e.Tuplet.Unit = ""
			without = append(without, *e)
		}
		want, wrong := groupTuplets(with)
		if got, _ := groupTuplets(without); !slices.Equal(got, want) {
			for i, e := range events {
				e.Tuplet = with[i].Tuplet
			}
		}
		if wrong != nil {
			m.problem("it has a tuplet the notation can't write")
		}
	}
	if m.trouble != "" {
		return
	}
	if _, wrong := parseMeasure(m.text(), drums); wrong != nil {
		m.problem("the notation can't write it: %s", wrong[0])
	}
}

// text returns the measure in the notation, which can't express one with
// trouble.
func (m *measureMusic) text() string {
	return formatMeasure(m.eachEvent(func(e *Event) Event { return *e }))
}

// eachEvent returns the voices that have anything in them, with a changed copy
// of every note and rest.
func (m *measureMusic) eachEvent(change func(e *Event) Event) [][]Event {
	var voices [][]Event
	for _, v := range m.voices {
		var events []Event
		for _, e := range v.events() {
			events = append(events, change(e))
		}
		if events != nil {
			voices = append(voices, events)
		}
	}
	return voices
}

// notShown lists what is in a measure but not in its text.
func (s *staffMusic) notShown(m *measureMusic) []string {
	found := slices.Clone(m.inexact)
	_, chordsShown := s.chordText(m)
	for _, v := range m.voices {
		for _, p := range v.pieces {
			if chordsShown && p.node != nil && p.node.name == "Harmony" {
				continue
			}
			for _, name := range s.unexpressed(p) {
				if !slices.Contains(found, name) {
					found = append(found, name)
				}
			}
		}
	}
	return found
}

// unexpressed names what a piece holds that the notation has no way to write.
func (s *staffMusic) unexpressed(p *piece) []string {
	if p.node == nil {
		return nil
	}
	parts := []*node{p.node}
	if p.event != nil {
		parts = nil
		for _, k := range p.node.kids {
			if k.name == "Note" {
				parts = append(parts, k.kids...)
			} else {
				parts = append(parts, k)
			}
		}
	}
	var found []string
	for _, n := range parts {
		_, shown := s.shown[n]
		name := n.name
		if shown || slices.Contains(basicElements, name) || slices.Contains(layoutElements, name) || s.drums && name == "head" {
			continue
		}
		if name == "Spanner" {
			if n.child("next") == nil {
				continue // it was mentioned where it starts
			}
			name = n.attr("type")
		}
		found = append(found, cmp.Or(elementNames[name], name))
	}
	return found
}

// foldTPC respells a tonal pitch class that would need more than two sharps or
// flats.
func foldTPC(tpc int) int {
	for tpc > 33 {
		tpc -= 12
	}
	for tpc < -1 {
		tpc += 12
	}
	return tpc
}

// pitchOfTPC names a tonal pitch class, in octave 0. MuseScore counts them in
// fifths: 13 is F, 14 is C, and 20 is F sharp.
func pitchOfTPC(tpc int) Pitch {
	fifths := tpc + 1 // from F with two flats up
	return Pitch{Step: []int{3, 0, 4, 1, 5, 2, 6}[(fifths%7+7)%7], Alter: fifths/7 - 2}
}

// tpc is the opposite of pitchOfTPC.
func (p Pitch) tpc() int { return strings.IndexByte("FCGDAEB", "CDEFGAB"[p.Step]) + 7*(p.Alter+2) - 1 }
