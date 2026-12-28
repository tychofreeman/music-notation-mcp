package core

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
)

// maxTuplet is the most notes a tuplet can squeeze in. Quarter depends on it.
const maxTuplet = 15

// Tuplet says how notes are squeezed: Actual notes in the time of Normal.
type Tuplet struct {
	Actual, Normal int
	Unit           string // the note value being counted, such as "e", or empty to work it out
}

// tupletGroup is the notes under one bracket: Normal notes of the unit long.
type tupletGroup struct {
	first, last int // indexes of events
	unit        string
}

var (
	tupletPattern = regexp.MustCompile(`^/(\d+)(?::(\d+)([whqest])?)?$`)

	// usualNormal is how many notes a tuplet normally takes the time of. Two
	// and four fill a dotted note, as in 6/8.
	usualNormal = map[int]int{2: 3, 3: 2, 4: 3, 5: 4, 6: 4, 7: 4, 8: 6, 9: 8,
		10: 8, 11: 8, 12: 8, 13: 8, 14: 8, 15: 8}
)

// parseTuplet reads "/5", "/5:3" or "/5:3e".
func parseTuplet(text string) (Tuplet, error) {
	m := tupletPattern.FindStringSubmatch(text)
	if m == nil {
		return Tuplet{}, fmt.Errorf("can't read tuplet %q (write it like /5, /5:4 or /5:4e)", text)
	}
	actual, _ := strconv.Atoi(m[1])
	normal, _ := strconv.Atoi(m[2])
	normal = cmp.Or(normal, usualNormal[actual])
	if actual < 2 || actual > maxTuplet || normal < 1 || normal > maxTuplet+1 || normal == actual {
		return Tuplet{}, fmt.Errorf("bad tuplet %q (it can have 2 to %d notes, in the time of another number)", text, maxTuplet)
	}
	return Tuplet{actual, normal, m[3]}, nil
}

// groupTuplets finds the notes under each bracket. It also returns the kinds
// of tuplet that some notes left incomplete.
func groupTuplets(events []Event) (groups []tupletGroup, incomplete []Tuplet) {
	var run []int // neighbouring notes in the same kind of tuplet, without grace notes
	finish := func() {
		if run == nil {
			return
		}
		if found, ok := divideTuplets(events, run); ok {
			groups = append(groups, found...)
		} else {
			incomplete = append(incomplete, events[run[0]].Tuplet)
		}
		run = nil
	}
	for i, e := range events {
		if e.Grace != "" {
			continue
		}
		if run != nil && e.Tuplet != events[run[0]].Tuplet {
			finish()
		}
		if e.Tuplet != (Tuplet{}) {
			run = append(run, i)
		}
	}
	finish()
	return groups, incomplete
}

// divideTuplets divides a run of notes into the shortest groups that use all
// of it. A group whose unit isn't given needs a note that is no longer than it.
func divideTuplets(events []Event, run []int) ([]tupletGroup, bool) {
	t := events[run[0]].Tuplet
	// Working backwards, best[i] holds the groups from run[i] on.
	best := make([][]tupletGroup, len(run)+1)
	best[len(run)] = []tupletGroup{}
	for i := len(run) - 1; i >= 0; i-- {
		var total Ticks
		shortest := 8 * Quarter
		for j := i; j < len(run) && best[i] == nil; j++ {
			length := events[run[j]].Length
			total += length
			shortest = min(shortest, length*Ticks(t.Actual)/Ticks(t.Normal))
			if j == i || best[j+1] == nil {
				continue
			}
			for unit, value := range noteValues {
				if total == value.length*Ticks(t.Normal) &&
					(unit == t.Unit || t.Unit == "" && shortest <= value.length) {
					best[i] = append([]tupletGroup{{run[i], run[j], unit}}, best[j+1]...)
				}
			}
		}
	}
	return best[0], best[0] != nil
}
