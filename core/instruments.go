package core

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// instruments.json was exported from music21's instrument tables. See
// THIRD_PARTY_NOTICES.md.
//
//go:embed instruments.json
var instrumentData []byte

// Instrument is what a score needs to know about an instrument.
type Instrument struct {
	Kind         string `json:"-"`    // such as Violin; a key of instruments.json
	Name         string `json:"name"` // as the description wrote it
	Abbreviation string `json:"abbreviation"`
	Program      int    `json:"program"` // General MIDI sound from 1, or 0 for none
	Drum         bool   `json:"drum"`
	DrumPitch    int    `json:"drumPitch"` // General MIDI drum from 1, or 0 for none

	// Transpose is how far it sounds from its written notes. A B-flat clarinet
	// sounds one step and two semitones lower: {-1, -2}.
	Transpose Interval `json:"transpose"`

	KindOf []string `json:"kindOf"` // more general kinds, such as Saxophone
}

// Interval is a distance in staff steps and semitones.
type Interval [2]int

type instrumentTables struct {
	Kinds map[string]Instrument          `json:"kinds"`
	Names map[string]string              `json:"names"` // to kind, in several languages
	Keyed map[string]map[string]Interval `json:"keyed"` // such as clarinet, then a or eflat
}

var loadInstruments = sync.OnceValue(func() instrumentTables {
	var t instrumentTables
	if err := json.Unmarshal(instrumentData, &t); err != nil {
		panic(err)
	}
	return t
})

// FindInstrument recognises an instrument from a name such as "Violin 2" or
// "Clarinet in A", ignoring words it doesn't know. It returns nil if there is
// no instrument in the name.
func FindInstrument(name string) *Instrument {
	tables := loadInstruments()
	phrases := phrasesIn(name)

	// The longest name wins, then the one that comes last, unless that is just
	// a more general kind of the one already found.
	var best *Instrument
	bestKind := ""
	for _, phrase := range phrases {
		kind, ok := tables.Names[phrase]
		if !ok || kind == bestKind {
			continue
		}
		found := tables.Kinds[kind]
		if best == nil || wordCount(found.Name) >= wordCount(best.Name) && !slices.Contains(best.KindOf, kind) {
			best, bestKind = &found, kind
		}
	}
	if best == nil {
		return nil
	}
	if keys := tables.Keyed[strings.ToLower(best.Name)]; keys != nil {
		for _, phrase := range phrases {
			if t, ok := keys[phrase]; ok {
				best.Transpose = t
				break
			}
		}
	}
	best.Name, best.Kind = name, bestKind
	return best
}

func wordCount(s string) int { return len(strings.Fields(s)) }

// phrasesIn lists every run of words in a name, shortest first, in lower case
// and without punctuation.
func phrasesIn(name string) []string {
	name = strings.Map(func(r rune) rune {
		if r < unicode.MaxASCII && (unicode.IsPunct(r) || unicode.IsSymbol(r)) {
			return -1
		}
		return unicode.ToLower(r)
	}, strings.ReplaceAll(name, ".", " "))
	words := strings.Fields(name)
	var phrases []string
	const longest = 6 // no known name has more words
	for size := 1; size <= min(longest, len(words)); size++ {
		for i := 0; i+size <= len(words); i++ {
			phrases = append(phrases, strings.Join(words[i:i+size], " "))
		}
	}
	return phrases
}
