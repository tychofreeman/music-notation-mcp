package core

import (
	"cmp"
	"encoding/json"
	"html"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// changedMarks makes changes that leave every note and marking alone, and makes
// sure that they did.
func (f *scoreFile) changedMarks(changes []change) (*scoreFile, error) {
	texts := func(f *scoreFile) (texts []string, err error) {
		err = f.eachStaff(func(_ int, _ *scorePart, s *staffMusic) error {
			for _, m := range s.measures {
				texts = append(texts, m.text()+m.trouble)
			}
			return nil
		})
		return texts, err
	}
	before, err := texts(f)
	if err != nil {
		return nil, err
	}
	changed, err := f.changed(changes)
	if err != nil {
		return nil, err
	}
	after, err := texts(changed)
	if err == nil && !slices.Equal(before, after) {
		err = scoreErrorf("the edit would have changed the notes, so nothing was written")
	}
	return changed, err
}

// insert puts an element that takes no time at a time in a measure: before the
// note that starts then, or else after the one that sounds, with a step back
// and forth again.
func (s *staffMusic) insert(m *measureMusic, at Ticks, text string) change {
	v := m.voices[0]
	stepping := func(from Ticks) string {
		if from == at {
			return inVoice + text
		}
		move := func(by Ticks) string {
			return inVoice + "<location><fractions>" + formatFraction(by) + "</fractions></location>"
		}
		return move(at-from) + inVoice + text + move(from-at)
	}
	for _, p := range v.pieces {
		if p.node == nil || p.event == nil && p.node.name != "Tuplet" {
			continue
		}
		if p.at == at {
			return change{p.node.start, p.node.start, text + inVoice}
		}
		if p.at < at && at < p.at+p.length {
			return change{p.node.end, p.node.end, stepping(p.at + p.length)}
		}
	}
	if v.node == nil {
		end := m.node.end - len("</Measure>")
		return change{end, end, "<voice>" + stepping(0) + inStaff + "    </voice>" + inStaff + "  "}
	}
	raw, isOpen := strings.CutSuffix(s.file.raw(v.node), "</voice>")
	if !isOpen { // it is <voice/>
		return change{v.node.start, v.node.end, "<voice>" + stepping(0) + inStaff + "    </voice>"}
	}
	end := v.node.start + len(strings.TrimRight(raw, " \n\r\t"))
	return change{end, end, stepping(v.end)}
}

// tempoMark is a tempo in a file, or one to write.
type tempoMark struct {
	bpm   float64 // quarter notes a minute
	shown bool    // it is printed as a number
	words string

	measure int         // from 0
	at      Ticks       // within it
	staff   *staffMusic // where it is
	node    *node       // nil if there is none
}

const usualTempo = 120 // where a score gives none

var (
	tagPattern = regexp.MustCompile(`<[^>]*>`)
)

func readTempo(s *staffMusic, n *node) tempoMark {
	perSecond, _ := strconv.ParseFloat(n.value("tempo"), 64)
	t := tempoMark{bpm: math.Round(perSecond*60*100) / 100, staff: s, node: n}
	if text := n.child("text"); text != nil {
		plain := symbolPattern.ReplaceAllString(s.file.raw(text), "♩")
		plain = html.UnescapeString(tagPattern.ReplaceAllString(plain, ""))
		t.shown = metronomePattern.MatchString(plain)
		t.words = strings.Join(strings.Fields(metronomePattern.ReplaceAllString(plain, " ")), " ")
	}
	return t
}

// text writes what is printed, as MuseScore does.
func (t tempoMark) text() string {
	words, number := html.EscapeString(t.words), ""
	if t.shown {
		number = "<sym>metNoteQuarterUp</sym> = " + strconv.FormatFloat(t.bpm, 'f', -1, 64)
	}
	if words != "" && t.shown {
		words += " "
	}
	if words != "" {
		words = "<b>" + words + "</b>"
	}
	return "<text>" + words + number + "</text>"
}

func (t tempoMark) speed() string {
	return "<tempo>" + strconv.FormatFloat(math.Round(t.bpm/60*1e6)/1e6, 'f', -1, 64) + "</tempo>"
}

func (t tempoMark) element(link int) string {
	const margin = inVoice + "  "
	return "<Tempo>" + margin + t.speed() + margin + "<followText>1</followText>" + margin + nameTag(link) + margin + t.text() + margin + "</Tempo>"
}

// setting returns the number and words that reading gives. Before is the tempo
// in force until then. A number that isn't printed counts if it changes that.
func (t tempoMark) setting(before float64) (bpm float64, words string) {
	if t.node != nil && (t.shown || t.bpm != before) {
		bpm = t.bpm
	}
	return bpm, t.words
}

// allStaves reads every staff of a score, without its separate parts.
func (f *scoreFile) allStaves() ([]*staffMusic, error) {
	var staves []*staffMusic
	for _, p := range f.parts() {
		for i := range p.staves {
			s, err := f.readMusic(p, i+1)
			if err != nil {
				return nil, err
			}
			staves = append(staves, s)
		}
	}
	return staves, nil
}

// breaks finds the elements that end a line, a page or a section after a
// measure, from 0.
func breaks(staves []*staffMusic, measure int) []*node {
	var found []*node
	for _, s := range staves {
		if measure < len(s.measures) {
			found = append(found, s.measures[measure].node.all("LayoutBreak")...)
		}
	}
	return found
}

func isLineBreak(n *node) bool { return n.value("subtype") == "line" }

// editMarks changes the tempo and the line breaks of a score, and notes in the
// result where. Separate parts get the tempo too, but have line breaks of their
// own.
func (f *scoreFile) editMarks(r *editRequest, result *EditResult) (*scoreFile, error) {
	main, err := f.allStaves()
	if err != nil {
		return nil, err
	}
	if len(main) == 0 || len(main[0].measures) == 0 {
		return nil, scoreErrorf("the score has no measures")
	}
	var found problems
	var changes []change
	wanted := map[int]tempoMark{} // by measure, from 0
	marks := tempos(main)
	o := object{map[string]any{"changes": r.changes}, "edit", &found}
	eachChange(o, len(main[0].measures), []string{"tempo", "tempo_text", "line_break"}, func(c object, number int) {
		if want, differs := c.wantedTempo(marks, number-1); differs {
			wanted[number-1] = want
			result.Tempos = append(result.Tempos, number)
		}
		if put := c.wantedBreak(main, number-1); put != nil {
			result.LineBreaks = append(result.LineBreaks, number)
			changes = append(changes, put...)
		}
	})
	if len(found) > 0 {
		return nil, &ScoreError{found}
	}
	slices.Sort(result.Tempos)
	slices.Sort(result.LineBreaks)
	tempoChanges, err := f.putTempos(marks, wanted)
	if err != nil {
		return nil, err
	}
	edited, err := f.changedMarks(append(changes, tempoChanges...))
	if err != nil {
		return nil, err
	}

	// Words alone go on at the tempo before them, which may be another one now.
	follows := map[int]bool{}
	for _, t := range marks {
		if bpm, _ := t.setting(inForce(marks, t)); bpm == 0 && t.at == 0 {
			follows[t.measure] = true
		}
	}
	for i, t := range wanted {
		follows[i] = !t.shown
	}
	return edited.followTempos(follows)
}

// inForce returns the tempo until a mark.
func inForce(marks []tempoMark, t tempoMark) float64 {
	_, before := tempoAt(marks, t.measure)
	return before
}

// followTempos gives the marks at the start of some measures, from 0, the tempo
// in force until then.
func (f *scoreFile) followTempos(follows map[int]bool) (*scoreFile, error) {
	var changes []change
	for _, score := range f.scores() {
		staves, err := score.allStaves()
		if err != nil {
			return nil, err
		}
		now := float64(usualTempo)
		for _, t := range tempos(staves) {
			speed := t.node.child("tempo")
			if !follows[t.measure] || t.at != 0 || t.shown || speed == nil {
				now = t.bpm
			} else if t.bpm != now {
				t.bpm = now
				changes = append(changes, change{speed.start, speed.end, t.speed()})
			}
		}
	}
	return f.changed(changes)
}

// putTempos writes tempos at the start of measures, from 0, in the score and
// its separate parts. A part that leaves out a tempo of the score still does.
func (f *scoreFile) putTempos(main []tempoMark, wanted map[int]tempoMark) ([]change, error) {
	first, err := f.lastLink()
	if err != nil {
		return nil, err
	}
	var changes []change
	for _, score := range f.scores() {
		staves, err := score.allStaves()
		if err != nil {
			return nil, err
		}
		marks := tempos(staves)
		for i, want := range wanted {
			if len(staves) == 0 || i >= len(staves[0].measures) {
				continue
			}
			inMain, _ := tempoAt(main, i)
			old, _ := tempoAt(marks, i)
			gone := !want.shown && want.words == ""
			link := first + 1 + i
			switch {
			case old.node == nil && (gone || inMain.node != nil):
			case old.node == nil:
				changes = append(changes, staves[0].insert(staves[0].measures[i], 0, want.element(link)))
			case gone:
				changes = append(changes, score.remove(old.node))
			case old.node.child("tempo") == nil || old.node.child("text") == nil:
				changes = append(changes, change{old.node.start, old.node.end, want.element(link)})
			default:
				speed, text := old.node.child("tempo"), old.node.child("text")
				changes = append(changes, change{speed.start, speed.end, want.speed()}, change{text.start, text.end, want.text()})
			}
		}
	}
	return changes, nil
}

// wantedTempo returns the tempo that an entry in changes asks for, and whether
// it differs from what is there. 0 takes away the number, and "" the words.
func (o object) wantedTempo(marks []tempoMark, measure int) (want tempoMark, differs bool) {
	want, before := tempoAt(marks, measure)
	bpm, words := want.setting(before)
	if o.has("tempo") {
		n, _ := o.fields["tempo"].(json.Number)
		tempo, err := n.Float64()
		if err != nil || tempo < 0 {
			o.problems.add("%s: tempo must be a positive number, or 0 for none", o.where)
		} else if tempo != bpm {
			want.bpm, want.shown, differs = tempo, tempo > 0, true
		}
	}
	if o.has("tempo_text") {
		if text := strings.Join(strings.Fields(o.text("tempo_text")), " "); text != words {
			want.words, differs = text, true
		}
	}
	return want, differs
}

// wantedBreak returns the changes that put in or take out a line break after a
// measure, as an entry in changes asks. A page break ends the line already.
func (o object) wantedBreak(staves []*staffMusic, measure int) []change {
	want := o.flag("line_break")
	if !o.has("line_break") {
		return nil
	}
	old := breaks(staves, measure)
	f, m := staves[0].file, staves[0].measures[measure].node
	if want && old == nil {
		at := m.start + strings.Index(f.raw(m), ">") + 1
		return []change{{at, at, inStaff + "  <LayoutBreak>" + inStaff + "    <subtype>line</subtype>" + inStaff + "    </LayoutBreak>"}}
	}
	var changes []change
	for _, n := range old {
		if !want && isLineBreak(n) {
			changes = append(changes, f.remove(n))
		}
	}
	return changes
}

// tempos finds the tempos of a score in order. They are usually on the top
// staff, but can be on any.
func tempos(staves []*staffMusic) []tempoMark {
	var marks []tempoMark
	for _, s := range staves {
		for i, m := range s.measures {
			for _, v := range m.voices {
				for _, p := range v.pieces {
					if p.node != nil && p.node.name == "Tempo" {
						t := readTempo(s, p.node)
						t.measure, t.at = i, p.at
						marks = append(marks, t)
					}
				}
			}
		}
	}
	slices.SortStableFunc(marks, func(a, b tempoMark) int { return cmp.Or(a.measure-b.measure, int(a.at-b.at)) })
	return marks
}

// tempoAt returns the tempo at the start of a measure, from 0, and the one in
// force until then.
func tempoAt(marks []tempoMark, measure int) (t tempoMark, before float64) {
	before = usualTempo
	for _, m := range marks {
		if m.measure < measure {
			before = m.bpm
		} else if m.measure == measure && m.at == 0 {
			return m, before
		}
	}
	return tempoMark{measure: measure}, before
}

// symbolPattern matches the note of a tempo where MuseScore writes its name.
var symbolPattern = regexp.MustCompile(`<sym>met\w+</sym>`)

// metronomePattern matches a printed tempo: a note value, = and a number. The
// note is a character of a music font.
var metronomePattern = regexp.MustCompile(`\(?(?:[\x{ECA0}-\x{ECBF}\x{E1D0}-\x{E1FF}\x{1D15E}-\x{1D16D}♩♪]\s*)+=\s*\d+(?:[.,]\d+)?\s*\)?`)
