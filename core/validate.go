package core

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Score is a checked description, ready to be written out.
type Score struct {
	Title, Composer string
	Parts           []Part
	Measures        []Measure
	Endings         []Ending
	HasPickup       bool
}

// Part is one player: a single staff, or several for a piano.
type Part struct {
	Name       string
	Instrument *Instrument
	Staves     []*Staff
	Drums      bool // a drum set, whose notes are drums
	Linked     bool // a standard staff, and tablature that shows the same notes

	hasTab bool // tab was given, even if something is wrong with it
	tuning Tuning
}

// Staff holds the music: Measures[measure][voice][event].
type Staff struct {
	Clef     string // empty to let MuseScore choose
	Measures [][][]Event
	Tab      Tuning                // for tablature
	Chords   map[int][]ChordSymbol // by measure, from 0

	where     string
	raw       []any
	rawChords []any
}

// Measure holds what applies to every staff. Settings that don't change in
// this measure are empty.
type Measure struct {
	Length                 Ticks
	Key                    *Key
	Time                   *Time
	Tempo                  float64
	TempoText              string
	Rehearsal              string
	RepeatStart, RepeatEnd bool
	Barline                string // "double", "final" or empty
	LineBreak              bool   // a new line of music starts after it
}

type Key struct {
	Fifths int // sharps, or flats if negative
	Mode   string
}

type Time struct{ Beats, BeatType int }

func (t Time) length() Ticks { return Ticks(t.Beats) * 4 * Quarter / Ticks(t.BeatType) }

// Ending is a first or second ending. First and Last count measures from 1.
type Ending struct {
	Numbers     []int
	First, Last int
	Repeat      bool // goes back when it ends
}

// StaffCount returns the number of staves in all the parts.
func (s *Score) StaffCount() int {
	n := 0
	for _, p := range s.Parts {
		n += len(p.Staves)
	}
	return n
}

// Summary describes a score that passed every check.
func (s *Score) Summary() string {
	return fmt.Sprintf("OK: %d staves, %d measures", s.StaffCount(), len(s.Measures))
}

var (
	keyPattern  = regexp.MustCompile(`^([A-G])([#b]?) (major|minor)$`)
	timePattern = regexp.MustCompile(`^([1-9]\d?)/(1|2|4|8|16|32)$`)
)

// Parse checks a JSON description. If anything is wrong the error is a
// *ScoreError listing every problem.
func Parse(data []byte) (*Score, error) {
	v, err := decode(data)
	if err != nil {
		return nil, err
	}
	fields, ok := v.(map[string]any)
	if !ok {
		return nil, scoreErrorf("the score must be a JSON object")
	}
	var found problems
	score := readScore(object{fields, "score", &found})
	if len(found) > 0 {
		return nil, &ScoreError{found}
	}
	return score, nil
}

func readScore(o object) *Score {
	found := o.problems
	o.allowOnly("title", "composer", "key", "time", "tempo", "tempo_text",
		"pickup", "parts", "changes", "endings")
	score := &Score{Title: "Untitled", Composer: o.text("composer")}
	if o.has("title") {
		score.Title = o.text("title")
	}
	opening := Measure{Key: &Key{0, "major"}, Time: &Time{4, 4}}
	readSettings(o, &opening)
	pickup := readPickup(o)
	score.HasPickup = pickup > 0

	rawParts, _ := o.fields["parts"].([]any)
	if len(rawParts) == 0 {
		found.add("score: 'parts' must be a non-empty list")
		return nil
	}
	var staves []*Staff
	for i, raw := range rawParts {
		part := readPart(i+1, raw, found)
		score.Parts = append(score.Parts, part)
		staves = append(staves, part.Staves...)
	}
	n := checkMeasureCounts(staves, found)
	if n == 0 {
		found.add("score: there are no measures")
		return nil
	}

	score.Measures = make([]Measure, n)
	score.Measures[0] = opening
	readChanges(o, score.Measures)
	time := opening.Time
	for i := range score.Measures {
		m := &score.Measures[i]
		if m.Time != nil {
			time = m.Time
		}
		m.Length = time.length()
	}
	if score.HasPickup {
		score.Measures[0].Length = pickup
	}

	score.Endings = readEndings(o, score.Measures)
	for i := range score.Parts {
		p := &score.Parts[i]
		for _, s := range p.Staves {
			readStaff(s, score.Measures, p.Drums, found)
			s.Chords = readChords(s.rawChords, 1, s.where, score.Measures, found)
		}
		if p.tuning != nil && len(p.Staves) == 1 {
			p.addTab(found)
		} else if !p.hasTab {
			p.rejectStrings(found)
		}
	}
	return score
}

// readSettings reads what both the score and an entry in changes can set.
func readSettings(o object, m *Measure) {
	if v, ok := o.fields["key"]; ok {
		s, _ := v.(string)
		if key := parseKey(s); key != nil {
			m.Key = key
		} else {
			o.problems.add("%s: bad key %s (expected e.g. 'G major', 'C# minor')", o.where, quote(v))
		}
	}
	if v, ok := o.fields["time"]; ok {
		s, _ := v.(string)
		if t := timePattern.FindStringSubmatch(s); t != nil {
			beats, _ := strconv.Atoi(t[1])
			beatType, _ := strconv.Atoi(t[2])
			m.Time = &Time{beats, beatType}
		} else {
			o.problems.add("%s: bad time %s (expected e.g. '4/4')", o.where, quote(v))
		}
	}
	if v, ok := o.fields["tempo"]; ok {
		n, _ := v.(json.Number)
		tempo, err := n.Float64()
		if err != nil || tempo <= 0 {
			o.problems.add("%s: tempo must be a positive number", o.where)
		}
		m.Tempo = tempo
	}
	m.TempoText = o.text("tempo_text")
}

func parseKey(text string) *Key {
	m := keyPattern.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	fifths := strings.Index("FCGDAEB", m[1]) - 1 + 7*alters[m[2]]
	if m[3] == "minor" {
		fifths -= 3
	}
	return &Key{fifths, m[3]}
}

// readPickup returns the length of the pickup measure, or 0 without one.
func readPickup(o object) Ticks {
	v := o.fields["pickup"]
	if v == nil {
		return 0
	}
	text := fmt.Sprint(v)
	if len(text) <= 20 && !strings.ContainsAny(text, "eEpPxX_") {
		if r, ok := new(big.Rat).SetString(text); ok && r.Sign() > 0 {
			r.Mul(r, big.NewRat(int64(Quarter), 1))
			if r.IsInt() && r.Num().IsInt64() && r.Num().Int64() <= int64(1000*Quarter) {
				return Ticks(r.Num().Int64())
			}
			o.problems.add("score: pickup %s isn't a length that notes can fill "+
				"(write a third of a beat as \"1/3\")", quote(v))
			return 0
		}
	}
	o.problems.add("score: pickup must be a positive number of quarter notes")
	return 0
}

func readPart(number int, raw any, found *problems) Part {
	where := fmt.Sprintf("part %d", number)
	fields, ok := raw.(map[string]any)
	if !ok {
		found.add("%s: must be an object", where)
		return Part{}
	}
	o := object{fields, where, found}
	part := Part{Name: o.text("name")}
	o.where = fmt.Sprintf("part %d (%s)", number, cmp.Or(part.Name, "unnamed"))
	o.allowOnly("name", "instrument", "clef", "measures", "chords", "staves", "tab", "tuning")

	instrument := cmp.Or(o.text("instrument"), part.Name)
	part.Instrument = FindInstrument(instrument)
	if part.Instrument == nil {
		found.add("%s: unknown instrument %q", o.where, instrument)
	}
	part.Name = cmp.Or(part.Name, instrument)
	part.Drums = part.Instrument != nil && part.Instrument.Kind == "DrumSet"
	if part.Drums {
		if o.has("clef") || o.has("tab") {
			found.add("%s: a drum part has no 'clef' or 'tab'", o.where)
		}
		if o.has("staves") {
			found.add("%s: a drum part takes 'measures', not 'staves'", o.where)
		}
	}
	part.tuning = readTab(o, &part)

	if o.has("staves") == o.has("measures") {
		found.add("%s: give either 'measures' or 'staves'", o.where)
		return part
	}
	if o.has("measures") {
		part.Staves = appendStaff(nil, o)
		return part
	}
	group, _ := o.fields["staves"].([]any)
	if len(group) == 0 {
		found.add("%s: 'staves' must be a non-empty list", o.where)
	}
	if o.has("chords") {
		found.add("%s: put 'chords' in the staff that they go above, inside 'staves'", o.where)
	}
	for i, raw := range group {
		fields, _ := raw.(map[string]any)
		s := object{fields, fmt.Sprintf("%s, staff %d", o.where, i+1), found}
		if fields != nil {
			s.allowOnly("clef", "measures", "chords")
		}
		part.Staves = appendStaff(part.Staves, s)
	}
	return part
}

func appendStaff(staves []*Staff, o object) []*Staff {
	raw, ok := o.fields["measures"].([]any)
	if !ok {
		o.problems.add("%s: 'measures' must be a list of strings", o.where)
		return staves
	}
	clef := o.text("clef")
	if _, isString := o.fields["clef"].(string); isString && !slices.Contains(clefs, clef) {
		o.problems.add("%s: %v", o.where, unknownClef(clef))
	}
	return append(staves, &Staff{Clef: clef, where: o.where, raw: raw, rawChords: o.list("chords")})
}

// checkMeasureCounts returns the number of measures in the longest staff.
func checkMeasureCounts(staves []*Staff, found *problems) int {
	longest, differ := 0, false
	var counts []string
	for _, s := range staves {
		longest = max(longest, len(s.raw))
		differ = differ || len(s.raw) != len(staves[0].raw)
		counts = append(counts, fmt.Sprintf("%s has %d", s.where, len(s.raw)))
	}
	if differ {
		found.add("staves have different numbers of measures: %s", strings.Join(counts, ", "))
	}
	return longest
}

// readChanges applies the entries in changes to their measures.
func readChanges(o object, measures []Measure) {
	names := []string{"key", "time", "tempo", "tempo_text", "rehearsal", "repeat_start", "repeat_end", "barline", "line_break"}
	eachChange(o, len(measures), names, func(c object, number int) {
		m := &measures[number-1]
		text := m.TempoText
		readSettings(c, m)
		if !c.has("tempo_text") {
			m.TempoText = text
		}
		if n, isNumber := c.fields["rehearsal"].(json.Number); isNumber {
			m.Rehearsal = n.String()
		} else {
			m.Rehearsal = c.text("rehearsal")
		}
		m.RepeatStart = c.flag("repeat_start")
		m.RepeatEnd = c.flag("repeat_end")
		m.LineBreak = c.flag("line_break")
		m.Barline = c.text("barline")
		if c.has("barline") && m.Barline != "double" && m.Barline != "final" {
			c.problems.add("%s: barline must be 'double' or 'final'", c.where)
		}
	})
}

// readEndings returns the endings in score order.
func readEndings(o object, measures []Measure) []Ending {
	var endings []Ending
	for _, raw := range o.list("endings") {
		fields, ok := raw.(map[string]any)
		if !ok {
			o.problems.add("endings: must be objects: %s", quote(raw))
			continue
		}
		object{fields, "endings", o.problems}.allowOnly("number", "from", "to")
		numbers := readEndingNumbers(fields["number"])
		first, firstOK := wholeNumber(fields["from"])
		last, lastOK := first, firstOK
		if to, given := fields["to"]; given {
			last, lastOK = wholeNumber(to)
		}
		if numbers == nil {
			o.problems.add("endings: 'number' must be a positive number or a list of them: %s", quote(raw))
		} else if !firstOK || !lastOK || first < 1 || last < first || last > len(measures) {
			o.problems.add("endings: 'from' and 'to' must be measures between 1 and %d: %s", len(measures), quote(raw))
		} else {
			endings = append(endings, Ending{Numbers: numbers, First: first, Last: last})
		}
	}
	slices.SortStableFunc(endings, func(a, b Ending) int { return a.First - b.First })

	// Endings that directly follow each other, such as 1 then 2, form a group.
	for start := 0; start < len(endings); {
		end := start + 1
		for end < len(endings) && endings[end].First == endings[end-1].Last+1 && endings[end].Numbers[0] != 1 {
			end++
		}
		if end < len(endings) && endings[end].First <= endings[end-1].Last {
			o.problems.add("endings: two endings overlap at measure %d", endings[end].First)
		}
		checkEndingGroup(endings[start:end], measures, o.problems)
		start = end
	}
	return endings
}

func readEndingNumbers(raw any) []int {
	list, ok := raw.([]any)
	if !ok {
		list = []any{raw}
	}
	var numbers []int
	for _, v := range list {
		n, ok := wholeNumber(v)
		if !ok || n < 1 {
			return nil
		}
		numbers = append(numbers, n)
	}
	return numbers
}

// checkEndingGroup checks endings that sit side by side, and marks the ones
// that go back.
func checkEndingGroup(group []Ending, measures []Measure, found *problems) {
	where := fmt.Sprintf("endings, measure %d", group[0].First)
	var used []string
	inOrder := true
	for i, e := range group {
		for _, n := range e.Numbers {
			used = append(used, strconv.Itoa(n))
			inOrder = inOrder && n == len(used)
		}
		group[i].Repeat = i < len(group)-1 // every ending but the last goes back
	}
	if !inOrder {
		found.add("%s: endings side by side must be numbered 1, 2, ... in order; got %s",
			where, strings.Join(used, ", "))
	}
	if last := group[0].Last; len(group) == 1 && !measures[last-1].RepeatEnd {
		found.add("%s: this ending needs a second one after it, or a repeat_end in measure %d", where, last)
	}
}

// voiceState is what a voice leaves open at the end of a measure. The numbers
// are the measures where each thing started, or 0.
type voiceState struct {
	slur, tie, hairpin int
	tiedFrom           []Pitch
}

func readStaff(s *Staff, measures []Measure, drums bool, found *problems) {
	states := map[int]*voiceState{} // by voice number
	for i, raw := range s.raw {
		number, where := i+1, fmt.Sprintf("%s, measure %d", s.where, i+1)
		if _, skip := raw.(unreadable); skip {
			s.Measures = append(s.Measures, [][]Event{{{WholeMeasure: true}}})
			clear(states)
			continue
		}
		var voices [][]Event
		if text, ok := raw.(string); ok {
			var wrong []string
			voices, wrong = parseMeasure(text, drums)
			for _, p := range wrong {
				found.add("%s: %s", where, p)
			}
		} else {
			found.add("%s: must be a string", where)
		}
		s.Measures = append(s.Measures, voices)
		if voices == nil {
			clear(states) // can't tell what was open, so don't report it as broken
			continue
		}
		if number == 1 && voices[0][0].Clef != "" {
			found.add("%s: set the opening clef with the staff's 'clef' field", where)
		}
		for v := 1; v <= maxVoices; v++ {
			state := states[v]
			vw := where
			if len(voices) > 1 || v > 1 {
				vw = fmt.Sprintf("%s, voice %d", where, v)
			}
			if v <= len(voices) {
				if state == nil {
					state = &voiceState{}
					states[v] = state
				}
				state.check(voices[v-1], measures[i].Length, number, vw, found)
			} else if state != nil {
				state.eachOpen(func(what string, since int) {
					found.add("%s: the %s from measure %d continues into a measure without this voice", vw, what, since)
				})
				delete(states, v)
			}
		}
	}
	for v := 1; v <= maxVoices; v++ {
		state := states[v]
		if state == nil {
			continue
		}
		where := s.where
		if v > 1 {
			where = fmt.Sprintf("%s, voice %d", where, v)
		}
		if state.slur > 0 {
			found.add("%s: slur opened in measure %d is never closed", where, state.slur)
		}
		if state.tie > 0 {
			found.add("%s: the last note has a tie leading nowhere", where)
		}
		if state.hairpin > 0 {
			found.add("%s: hairpin opened in measure %d is never closed "+
				"(end it with a dynamic, or ! on its last note)", where, state.hairpin)
		}
	}
}

func (s *voiceState) eachOpen(f func(what string, since int)) {
	if s.slur > 0 {
		f("slur", s.slur)
	}
	if s.tie > 0 {
		f("tie", s.tie)
	}
	if s.hairpin > 0 {
		f("hairpin", s.hairpin)
	}
}

// check looks at one measure of a voice, and updates what it leaves open.
func (s *voiceState) check(events []Event, want Ticks, number int, where string, found *problems) {
	if events[0].WholeMeasure {
		if s.tie > 0 {
			found.add("%s: the tie from measure %d leads into a rest", where, s.tie)
			s.tie = 0
		}
		return
	}
	var got Ticks
	for _, e := range events {
		got += e.Length
	}
	if got < want {
		found.add("%s: has %s quarter-note beats, needs %s (%s short)", where, got, want, want-got)
	} else if got > want {
		found.add("%s: has %s quarter-note beats, needs %s (%s over)", where, got, want, got-want)
	}

	_, incomplete := groupTuplets(events)
	for _, t := range incomplete {
		found.add("%s: tuplet group is incomplete (%d in the time of %d)", where, t.Actual, t.Normal)
	}
	for _, e := range events {
		if e.SlurOpen {
			if s.slur > 0 {
				found.add("%s: slur opened inside the slur from measure %d", where, s.slur)
			}
			s.slur = number
		}
		if e.SlurClose {
			if s.slur == 0 {
				found.add("%s: slur closed but never opened", where)
			}
			s.slur = 0
		}
		if e.Grace != "" {
			continue
		}
		if s.tie > 0 && !slices.ContainsFunc(e.Pitches, func(p Pitch) bool { return slices.Contains(s.tiedFrom, p) }) {
			found.add("%s: the tie from measure %d doesn't reach the same pitch", where, s.tie)
		}
		s.tie = 0
		if e.Tied {
			s.tie, s.tiedFrom = number, e.Pitches
		}
		// A dynamic or a new hairpin ends the open one just before this note;
		// "!" ends it with this note.
		ended := s.hairpin > 0 && (e.Dynamic != "" || e.Hairpin != "")
		if ended {
			s.hairpin = 0
		}
		if e.Hairpin != "" {
			s.hairpin = number
		}
		if e.HairpinEnd {
			if s.hairpin == 0 && !ended {
				found.add("%s: hairpin closed but never opened", where)
			}
			s.hairpin = 0
		}
	}
}

// String gives a length in quarter notes, such as 1.5.
func (t Ticks) String() string {
	s := strconv.FormatFloat(float64(t)/float64(Quarter), 'f', 3, 64)
	return strings.TrimRight(strings.TrimRight(s, "0"), ".")
}

// eachChange reads the entries in changes, each about one of count measures,
// and passes on the good ones.
func eachChange(o object, count int, names []string, read func(c object, measure int)) {
	seen := map[int]bool{}
	for _, raw := range o.list("changes") {
		fields, _ := raw.(map[string]any)
		number, ok := wholeNumber(fields["measure"])
		if !ok || number < 1 || number > count {
			o.problems.add("changes: 'measure' must be between 1 and %d: %s", count, quote(raw))
			continue
		}
		c := object{fields, fmt.Sprintf("changes, measure %d", number), o.problems}
		c.allowOnly(append([]string{"measure"}, names...)...)
		if seen[number] {
			o.problems.add("%s: listed twice; merge into one entry", c.where)
		}
		seen[number] = true
		read(c, number)
	}
}
