package core

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Ticks measure musical time exactly: every duration the format allows,
// including dotted notes and tuplets, is a whole number of them.
type Ticks int

// Quarter is the length of a quarter note. It is also the MusicXML "divisions".
// A 32nd note with up to two dots can be divided by anything up to maxTuplet.
const Quarter Ticks = 32 * 4 * 9 * 5 * 7 * 11 * 13

const maxVoices = 4

// Pitch is a note name, such as F#3, at sounding pitch.
type Pitch struct {
	Step   int // 0 for C to 6 for B
	Alter  int // semitones: 1 for a sharp, -1 for a flat
	Octave int
	Drum   string // for a drum, its name; the rest is then its place on the staff
}

// String spells a pitch as a description does.
func (p Pitch) String() string {
	if p.Drum != "" {
		return p.Drum
	}
	return fmt.Sprintf("%c%s%d", "CDEFGAB"[p.Step], alterNames[p.Alter], p.Octave)
}

// Event is one note, chord or rest, with its markings.
type Event struct {
	Pitches      []Pitch // empty for a rest
	Length       Ticks   // zero for a grace note
	WholeMeasure bool    // the R token: a rest that fills the measure

	NoteType string // MusicXML name of the written note value, before dots
	Dots     int
	Tuplet   Tuplet // zero for a note of ordinary length
	Tied     bool   // tied to the next note

	SlurOpen, SlurClose bool
	HairpinEnd          bool   // the open hairpin ends with this note
	Hairpin             string // "<" or ">" when a hairpin starts here

	Grace         string // "grace" or "appog"
	Articulations []string
	Dynamic       string
	Clef          string
	Lyric, Text   string
	Finger        string
	Fermata       bool

	Figures      [][]Figure // figured bass: stacks that follow each other
	StringChoice []int      // strings the description asked for, one per pitch
	Strings      []int      // strings to play on in tablature, one per pitch
}

func (e *Event) isRest() bool { return len(e.Pitches) == 0 }

type noteValue struct {
	name   string
	length Ticks
}

var (
	noteValues = map[string]noteValue{
		"w": {"whole", 4 * Quarter}, "h": {"half", 2 * Quarter}, "q": {"quarter", Quarter},
		"e": {"eighth", Quarter / 2}, "s": {"16th", Quarter / 4}, "t": {"32nd", Quarter / 8},
	}
	articulations = []string{"stacc", "ten", "acc", "marc", "up", "down"}
	dynamics      = []string{"ppp", "pp", "p", "mp", "mf", "f", "ff", "fff", "sf", "sfz", "fp"}
	clefs         = []string{"treble", "bass", "alto", "tenor", "treble8vb", "bass8vb"}

	pitchPattern = regexp.MustCompile(`^([A-G])(##|bb|#|b)?(\d)$`)
	notePattern  = tokenPattern(`[A-G](?:##|bb|#|b)?\d`)
	drumPattern  = tokenPattern(`[a-z]\w*`)
	alterNames   = map[int]string{-2: "bb", -1: "b", 1: "#", 2: "##"}
	alters       = map[string]int{"": 0, "#": 1, "##": 2, "b": -1, "bb": -2}
)

// tokenPattern matches one note, chord or rest, given how a note is named.
func tokenPattern(note string) *regexp.Regexp {
	return regexp.MustCompile(
		`^(\()?` + // 1: slur opens
			`(\[[^\]]*\]|r|` + note + `)` + // 2: what sounds
			`:([whqest])(\.{0,2})(/[0-9:]+[whqest]?)?` + // 3, 4, 5: note value, dots, tuplet
			`(~)?` + // 6: tie
			`(?:\{([^}]*)\})?` + // 7: markings
			`(\))?` + // 8: slur closes
			`(?:\s+|$)`)
}

func parsePitch(text string) (Pitch, error) {
	m := pitchPattern.FindStringSubmatch(text)
	if m == nil {
		return Pitch{}, fmt.Errorf("bad pitch %q (expected something like C4, F#3, Bb2)", text)
	}
	octave, _ := strconv.Atoi(m[3])
	return Pitch{Step: strings.Index("CDEFGAB", m[1]), Alter: alters[m[2]], Octave: octave}, nil
}

// parseMeasure turns "C5:h D5:h | C4:w" into one list of events per voice.
// It reports at most one problem per voice. In a drum part, notes are drum
// names.
func parseMeasure(text string, drums bool) ([][]Event, []string) {
	texts := strings.Split(text, "|")
	if len(texts) > maxVoices {
		return nil, []string{fmt.Sprintf("has %d voices; a staff can have at most %d", len(texts), maxVoices)}
	}
	var voices [][]Event
	var problems []string
	for i, t := range texts {
		t = strings.TrimSpace(t)
		if t == "R" || t == "" && len(texts) == 1 {
			voices = append(voices, []Event{{WholeMeasure: true}})
			continue
		}
		events, err := parseVoice(t, drums)
		if err == nil && i > 0 && slices.ContainsFunc(events, func(e Event) bool { return e.Clef != "" }) {
			err = fmt.Errorf("put clef changes in the first voice")
		}
		if err != nil {
			prefix := ""
			if len(texts) > 1 {
				prefix = fmt.Sprintf("voice %d: ", i+1)
			}
			problems = append(problems, prefix+err.Error())
			continue
		}
		voices = append(voices, events)
	}
	if problems != nil {
		return nil, problems
	}
	return voices, nil
}

func parseVoice(text string, drums bool) ([]Event, error) {
	if text == "" {
		return nil, fmt.Errorf("is empty (write R for a whole-measure rest)")
	}
	pattern := notePattern
	if drums {
		pattern = drumPattern
	}
	var events []Event
	afterGrace := false
	for text != "" {
		m := pattern.FindStringSubmatch(text)
		if m == nil {
			return nil, fmt.Errorf("can't read %q", strings.Fields(text)[0])
		}
		text = text[len(m[0]):]
		ev, err := parseEvent(m, drums)
		if err != nil {
			return nil, err
		}
		if afterGrace && ev.isRest() {
			return nil, fmt.Errorf("a grace note must come before a note, not a rest")
		}
		afterGrace = ev.Grace != ""
		events = append(events, ev)
	}
	if afterGrace {
		return nil, fmt.Errorf("a grace note must come before a note in the same measure")
	}
	return events, nil
}

// parseEvent reads one token from the groups that a token pattern matched.
func parseEvent(m []string, drums bool) (Event, error) {
	value := noteValues[m[3]]
	ev := Event{
		NoteType: value.name, Dots: len(m[4]), Tied: m[6] != "",
		SlurOpen: m[1] != "", SlurClose: m[8] != "",
	}
	ev.Length = dotted(value.length, ev.Dots)
	if m[5] != "" {
		var err error
		if ev.Tuplet, err = parseTuplet(m[5]); err != nil {
			return ev, err
		}
		ev.Length = ev.Length * Ticks(ev.Tuplet.Normal) / Ticks(ev.Tuplet.Actual)
	}

	var names []string
	if chord, ok := strings.CutPrefix(m[2], "["); ok {
		names = strings.Fields(strings.TrimSuffix(chord, "]"))
		if len(names) == 0 {
			return ev, fmt.Errorf("empty chord []")
		}
	} else if m[2] != "r" {
		names = []string{m[2]}
	}
	for _, name := range names {
		if drums {
			d := findDrum(name)
			if d == nil {
				return ev, fmt.Errorf("unknown drum %q (use %s)", name, drumNames())
			}
			ev.Pitches = append(ev.Pitches, d.note())
			continue
		}
		p, err := parsePitch(name)
		if err != nil {
			return ev, err
		}
		ev.Pitches = append(ev.Pitches, p)
	}

	if ev.isRest() && ev.Tied {
		return ev, fmt.Errorf("a rest can't be tied")
	}
	if ev.isRest() && (ev.SlurOpen || ev.SlurClose) {
		return ev, fmt.Errorf("a slur must start and end on a note, not a rest")
	}
	for _, marking := range strings.Split(m[7], ",") {
		if marking = strings.TrimSpace(marking); marking == "" {
			continue
		}
		if err := ev.addMarking(marking); err != nil {
			return ev, err
		}
	}
	if ev.isRest() && (ev.Articulations != nil || ev.Lyric != "" || ev.Finger != "") {
		return ev, fmt.Errorf("a rest can't have articulations, fingerings or lyrics")
	}
	if ev.isRest() && (ev.Figures != nil || ev.StringChoice != nil) {
		return ev, fmt.Errorf("a rest can't have figures or strings")
	}
	if drums && (ev.Figures != nil || ev.StringChoice != nil || ev.Clef != "") {
		return ev, fmt.Errorf("a drum part can't have figures, strings or clefs")
	}
	if ev.Grace != "" {
		switch {
		case ev.isRest():
			return ev, fmt.Errorf("a rest can't be a grace note")
		case ev.Tied || m[4] != "" || m[5] != "":
			return ev, fmt.Errorf("a grace note can't be tied, dotted or in a tuplet")
		case ev.Dynamic != "" || ev.Fermata || ev.Lyric != "" || ev.Text != "" ||
			ev.Clef != "" || ev.Hairpin != "" || ev.HairpinEnd || ev.Figures != nil:
			return ev, fmt.Errorf("a grace note takes only articulations and fingerings; " +
				"put other markings on the note after it")
		}
		ev.Length = 0
	}
	return ev, nil
}

func (e *Event) addMarking(marking string) error {
	name, value, _ := strings.Cut(marking, "=")
	switch {
	case slices.Contains(articulations, marking):
		e.Articulations = append(e.Articulations, marking)
	case slices.Contains(dynamics, marking):
		e.Dynamic = marking
	case marking == "ferm":
		e.Fermata = true
	case marking == "grace" || marking == "appog":
		e.Grace = marking
	case marking == "<" || marking == ">":
		e.Hairpin = marking
	case marking == "!":
		e.HairpinEnd = true
	case name == "clef":
		if !slices.Contains(clefs, value) {
			return unknownClef(value)
		}
		e.Clef = value
	case name == "lyric" && value != "":
		e.Lyric = value
	case name == "text" && value != "":
		e.Text = value
	case name == "finger" && value != "" && strings.Trim(value, "0123456789") == "":
		e.Finger = value
	case name == "fig" && value != "":
		figures, err := parseFigures(value)
		if err != nil {
			return err
		}
		e.Figures = figures
	case name == "string" && value != "":
		e.StringChoice = nil
		for _, s := range strings.Fields(value) {
			n, err := strconv.Atoi(s)
			if err != nil {
				return fmt.Errorf("bad string %q (expected a number, with 1 for the highest string)", s)
			}
			e.StringChoice = append(e.StringChoice, n)
		}
	default:
		return fmt.Errorf("unknown marking %q", marking)
	}
	return nil
}

func unknownClef(name string) error {
	return fmt.Errorf("unknown clef %q (use %s)", name, strings.Join(clefs, ", "))
}

// dotted returns the length of a note value with up to two dots.
func dotted(length Ticks, dots int) Ticks { return length * []Ticks{4, 6, 7}[dots] / 4 }
