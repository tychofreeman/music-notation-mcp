package core

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ChordSymbol is the name of a chord above a staff, such as Am7. It needs no
// note under it.
type ChordSymbol struct {
	At   Ticks  // within the measure
	Root *Pitch // at sounding pitch, in any octave; nil for N.C.
	Kind string // what follows the root, such as m7
	Bass *Pitch // of a slash chord, or nil
}

const noChord = "N.C."

var (
	chordPattern = regexp.MustCompile(`^([A-G](?:##|bb|#|b)?)` +
		`((?:maj|min|mi|ma|m|M|dim|aug|sus|add|omit|no|alt|t|o|ø|°|\^|\+|-|[#b]?\d+|/\d+|[(),])*)` +
		`(?:/([A-G](?:##|bb|#|b)?))?$`)
	chordTokenPattern = regexp.MustCompile(`^(\S+?)(?::([whqest])(\.{0,2}))?$`)
)

func parseChord(name string) (ChordSymbol, error) {
	if name == noChord {
		return ChordSymbol{Kind: noChord}, nil
	}
	m := chordPattern.FindStringSubmatch(name)
	if m == nil {
		return ChordSymbol{}, fmt.Errorf("can't read chord %q (expected something like G, Am7, F#dim7, Bbmaj7, Dsus4, G/B or N.C.)", name)
	}
	note := func(text string) *Pitch {
		if text == "" {
			return nil
		}
		p, _ := parsePitch(text + "4")
		return &p
	}
	return ChordSymbol{Root: note(m[1]), Kind: m[2], Bass: note(m[3])}, nil
}

// String names a chord as parseChord reads it.
func (c ChordSymbol) String() string {
	note := func(p *Pitch) string { return strings.TrimRight(p.String(), "0123456789") }
	text := c.Kind
	if c.Root != nil {
		text = note(c.Root) + text
	}
	if c.Bass != nil {
		text += "/" + note(c.Bass)
	}
	return text
}

// parseChords reads the chord symbols of a measure, such as "G:h Am7:q D7".
func parseChords(text string, length Ticks) ([]ChordSymbol, error) {
	var chords []ChordSymbol
	var at Ticks
	tokens := strings.Fields(text)
	for i, token := range tokens {
		m := chordTokenPattern.FindStringSubmatch(token)
		if m[1] != "r" {
			c, err := parseChord(m[1])
			if err != nil {
				return nil, err
			}
			c.At = at
			chords = append(chords, c)
		}
		switch {
		case m[2] != "":
			at += dotted(noteValues[m[2]].length, len(m[3]))
		case i < len(tokens)-1:
			return nil, fmt.Errorf("say how long %s lasts, such as %s:h (only the last one can leave that out)", m[1], m[1])
		case at >= length:
			return nil, fmt.Errorf("there is no time left for %s", m[1])
		default:
			at = length
		}
	}
	if len(tokens) > 0 && at != length {
		return nil, fmt.Errorf("has %s quarter-note beats, needs %s", at, length)
	}
	return chords, nil
}

// formatChords writes chord symbols as parseChords reads them. It reports false
// if they are at times that the notation can't write.
func formatChords(chords []ChordSymbol, length Ticks) (string, bool) {
	var tokens []string
	var at Ticks
	// lasting writes something that lasts until a time, going on with r.
	lasting := func(name string, until Ticks) {
		for _, letter := range []string{"w", "h", "q", "e", "s", "t"} {
			for dots := 2; dots >= 0; dots-- {
				value := dotted(noteValues[letter].length, dots)
				for at+value <= until {
					tokens = append(tokens, name+":"+letter+strings.Repeat(".", dots))
					name, at = "r", at+value
				}
			}
		}
	}
	for i, c := range chords {
		if i == 0 {
			lasting("r", c.At)
		}
		if at != c.At || at >= length {
			return "", false
		}
		if i == len(chords)-1 {
			tokens = append(tokens, c.String())
		} else {
			lasting(c.String(), chords[i+1].At)
		}
	}
	return strings.Join(tokens, " "), true
}

// readChords reads the chord symbols that a description or an edit gives, by
// measure from 0. The list starts at the measure with number first. Null says
// nothing about a measure.
func readChords(raw []any, first int, where string, measures []Measure, found *problems) map[int][]ChordSymbol {
	chords := map[int][]ChordSymbol{}
	for i, v := range raw {
		number := first + i
		where := fmt.Sprintf("%s, chords, measure %d", where, number)
		text, isString := v.(string)
		switch {
		case number > len(measures):
			found.add("%s: the score has only %d", where, len(measures))
		case v == nil:
		case !isString:
			found.add("%s: must be a string", where)
		default:
			c, err := parseChords(text, measures[number-1].Length)
			if err != nil {
				found.add("%s: %v", where, err)
			}
			chords[number-1] = c
		}
	}
	return chords
}

// chordMark is a chord symbol in a file.
type chordMark struct {
	ChordSymbol
	node *node
}

// chords finds the chord symbols of a measure. It reports false if there is one
// that the notation can't write.
func (s *staffMusic) chords(m *measureMusic) (marks []chordMark, ok bool) {
	ok = true
	for _, v := range m.voices {
		for _, p := range v.pieces {
			if p.node == nil || p.node.name != "Harmony" {
				continue
			}
			c, known := s.readChord(p.node)
			c.At = p.at
			ok = ok && known
			marks = append(marks, chordMark{c, p.node})
		}
	}
	slices.SortStableFunc(marks, func(a, b chordMark) int { return cmp.Compare(a.At, b.At) })
	return marks, ok
}

// chordText writes the chord symbols of a measure, if the notation can.
func (s *staffMusic) chordText(m *measureMusic) (string, bool) {
	marks, ok := s.chords(m)
	if !ok {
		return "", false
	}
	var chords []ChordSymbol
	for _, c := range marks {
		chords = append(chords, c.ChordSymbol)
	}
	return formatChords(chords, m.length)
}

// readChord reads a chord symbol, and reports whether that is all there is to
// it.
func (s *staffMusic) readChord(n *node) (ChordSymbol, bool) {
	note := func(name string) *Pitch {
		if n.child(name) == nil {
			return nil
		}
		p := pitchOfTPC(foldTPC(n.number(name) - s.chordShift()))
		return &p
	}
	c := ChordSymbol{Root: note("root"), Kind: n.value("name"), Bass: note("base")}
	for _, k := range n.kids {
		if slices.Contains([]string{"degree", "function", "leftParen", "rightParen"}, k.name) || k.name == "harmonyType" && k.text != "0" {
			return c, false
		}
	}
	again, err := parseChord(c.String())
	return c, err == nil && again.Kind == c.Kind && (again.Bass == nil) == (c.Bass == nil)
}

// chordShift returns how many fifths higher chord symbols are written than they
// sound. Like notes, they follow a transposing instrument.
func (s *staffMusic) chordShift() int {
	if s.file.concertPitch() {
		return 0
	}
	return 12*s.transpose[0] - 7*s.transpose[1]
}

// chordElement writes a chord symbol for a file, with the number of its link.
func (s *staffMusic) chordElement(c ChordSymbol, link int) string {
	const margin = inVoice + "  "
	text := "<Harmony>" + margin + nameTag(link)
	note := func(name string, p *Pitch) {
		if p != nil {
			text += fmt.Sprintf("%s<%s>%d</%s>", margin, name, foldTPC(p.tpc()+s.chordShift()), name)
		}
	}
	note("root", c.Root)
	if c.Kind != "" {
		text += margin + "<name>" + c.Kind + "</name>"
	}
	note("base", c.Bass)
	return text + margin + "</Harmony>"
}

// editChords replaces the chord symbols of the measures that an edit gives, on
// the staff and in the separate parts that show it. It returns the measures
// that change.
func (f *scoreFile) editChords(r *editRequest) (*scoreFile, []int, error) {
	p, shown, err := f.staff(r.part, &r.staff)
	if err != nil {
		return nil, nil, err
	}
	copies, err := f.copies(p, r.staff)
	if err != nil {
		return nil, nil, err
	}
	if err := checkEditable(copies); err != nil {
		return nil, nil, err
	}
	var found problems
	wanted := readChords(r.chords, r.first, p.name, shown.info, &found)
	if len(found) > 0 {
		return nil, nil, &ScoreError{found}
	}
	link, err := f.lastLink()
	if err != nil {
		return nil, nil, err
	}
	var changes []change
	var changed []int
	for i, m := range shown.measures {
		want, given := wanted[i]
		text, _ := formatChords(want, m.length)
		if now, ok := shown.chordText(m); !given || ok && now == text {
			continue
		}
		changed = append(changed, m.number)
		for _, c := range copies {
			if c.shown(copies[0], c.old.hasChords(), copies[0].old.hasChords()) && i < len(c.old.measures) {
				changes = append(changes, c.old.putChords(c.old.measures[i], want, link+1)...)
			}
		}
		link += len(want)
	}
	edited, err := f.changedMarks(changes)
	if err != nil {
		return nil, nil, err
	}
	_, now, err := edited.staff(fmt.Sprint(p.number), &r.staff)
	if err != nil {
		return nil, nil, err
	}
	for i, want := range wanted {
		text, _ := formatChords(want, now.measures[i].length)
		if got, _ := now.chordText(now.measures[i]); got != text {
			return nil, nil, scoreErrorf("the chord symbols of measure %d would have read %q instead of %q, so nothing was written", i+1, got, text)
		}
	}
	return edited, changed, nil
}

func (s *staffMusic) hasChords() bool {
	return slices.ContainsFunc(s.measures, func(m *measureMusic) bool {
		marks, _ := s.chords(m)
		return marks != nil
	})
}

// putChords gives a measure other chord symbols. Those that are there already
// stay. The new ones get link numbers from link on.
func (s *staffMusic) putChords(m *measureMusic, want []ChordSymbol, link int) []change {
	var changes []change
	old, _ := s.chords(m)
	for i, c := range want {
		same := slices.IndexFunc(old, func(o chordMark) bool { return o.At == c.At && o.String() == c.String() })
		if same >= 0 {
			old = slices.Delete(old, same, same+1)
			continue
		}
		changes = append(changes, s.insert(m, c.At, s.chordElement(c, link+i)))
	}
	for _, o := range old {
		changes = append(changes, s.file.remove(o.node))
	}
	return changes
}
