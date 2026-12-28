package core

import "strings"

// drum is one instrument of a drum set.
type drum struct {
	name  string // as written in a description
	title string // as shown in MuseScore
	midi  int    // General MIDI drum sound
	place string // where it sits on the staff, read as if in treble clef
	head  string // MusicXML notehead, or empty for a normal one
}

var drums = []drum{
	{"kick", "Bass Drum", 36, "F4", ""},
	{"snare", "Snare Drum", 38, "C5", ""},
	{"stick", "Side Stick", 37, "C5", "x"},
	{"hihat", "Closed Hi-Hat", 42, "G5", "x"},
	{"openhat", "Open Hi-Hat", 46, "G5", "circle-x"},
	{"pedalhat", "Pedal Hi-Hat", 44, "D4", "x"},
	{"ride", "Ride Cymbal", 51, "F5", "x"},
	{"bell", "Ride Bell", 53, "F5", "diamond"},
	{"crash", "Crash Cymbal", 49, "A5", "x"},
	{"splash", "Splash Cymbal", 55, "B5", "x"},
	{"china", "China Cymbal", 52, "C6", "x"},
	{"tom1", "High Tom", 50, "E5", ""},
	{"tom2", "Middle Tom", 47, "D5", ""},
	{"floor", "Floor Tom", 43, "A4", ""},
	{"cowbell", "Cowbell", 56, "E5", "triangle"},
	{"tambourine", "Tambourine", 54, "B4", "x"},
	{"clap", "Hand Clap", 39, "B4", "slash"},
}

func findDrum(name string) *drum {
	for i := range drums {
		if drums[i].name == name {
			return &drums[i]
		}
	}
	return nil
}

func drumNames() string {
	var names []string
	for _, d := range drums {
		names = append(names, d.name)
	}
	return strings.Join(names, ", ")
}

// note returns the drum as a note at its place on the staff.
func (d *drum) note() Pitch {
	p, err := parsePitch(d.place)
	if err != nil {
		panic(err) // the table above is wrong
	}
	p.Drum = d.name
	return p
}

// drumsIn lists the drums that a part uses.
func drumsIn(p Part) []drum {
	used := map[string]bool{}
	p.eachEvent(func(_ string, e *Event) {
		for _, n := range e.Pitches {
			used[n.Drum] = true
		}
	})
	var found []drum
	for _, d := range drums {
		if used[d.name] {
			found = append(found, d)
		}
	}
	return found
}
