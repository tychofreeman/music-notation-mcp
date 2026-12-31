package core

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// A score can show the same music in several places: on a standard staff and as
// tablature, and in the separate parts made with File > Parts, which are whole
// scores inside the score. MuseScore links the elements that belong together, so
// that changing one changes them all. The file has <linkedMain/> in the first of
// them, and in the others <linked> with how far off the first is, counted from
// the same time on the staff they are linked to. Where several linked elements
// share a place, they are told apart by counting.
//
// Those counts depend on the elements around. So an edit first gives every set
// of linked elements a number, in a <lid> element, and turns the numbers back
// into MuseScore's form when all is in place.

// place is where MuseScore looks for an element.
type place struct {
	staff, voice int // staff is an id in the main score
	time         Ticks
}

// scoreElement is something on a staff, with where it is.
type scoreElement struct {
	*node
	score   int // 0 for the main score, then the separate parts
	at      place
	from    place // where MuseScore measures from: on the staff this one is linked to
	measure int   // from 0
}

// scores returns the score itself and then its separate parts. They share the
// file, but each has parts and staves of its own.
func (f *scoreFile) scores() []*scoreFile {
	all := []*scoreFile{f}
	for _, n := range f.root.all("Score") {
		all = append(all, &scoreFile{mscz: f.mscz, mscx: f.mscx, root: n, writtenStrings: f.writtenStrings})
	}
	return all
}

// changed returns the file with changes made to it.
func (f *scoreFile) changed(changes []change) (*scoreFile, error) {
	new := &scoreFile{mscz: f.mscz, mscx: applyChanges(f.mscx, changes)}
	if err := new.parse(); err != nil {
		return nil, fmt.Errorf("the edit would have damaged the file, so nothing was written: %w", err)
	}
	return new, nil
}

// withoutMultiRests takes out the measures that stand for several measures of
// rest. MuseScore makes them again when it opens the file.
func (f *scoreFile) withoutMultiRests() (*scoreFile, error) {
	var changes []change
	for _, score := range f.scores() {
		for _, staff := range score.root.all("Staff") {
			for _, m := range staff.all("Measure") {
				if m.child("multiMeasureRest") != nil {
					changes = append(changes, f.remove(m))
				}
			}
		}
	}
	return f.changed(changes)
}

// remove takes out an element and the space before it.
func (f *scoreFile) remove(n *node) change {
	return change{len(strings.TrimRight(string(f.mscx[:n.start]), " \n\r\t")), n.end, ""}
}

// linkedStaff returns the id of the first staff in the main score that shows
// the same music as this one, itself included.
func linkedStaff(staff *node, main bool) int {
	var ids []int
	for _, n := range staff.all("linkedTo") {
		if id, err := strconv.Atoi(strings.TrimSpace(n.text)); err == nil {
			ids = append(ids, id)
		}
	}
	if own, err := strconv.Atoi(staff.attr("id")); err == nil && (main || ids == nil) {
		ids = append(ids, own)
	}
	if ids == nil {
		return 0
	}
	return slices.Min(ids)
}

// elements visits everything on the staves, in the order of the file.
func (f *scoreFile) elements(visit func(e scoreElement)) error {
	for i, score := range f.scores() {
		for _, p := range score.parts() {
			for j, staff := range p.staves {
				s, err := score.readMusic(p, j+1)
				if err != nil {
					return err
				}
				own, _ := strconv.Atoi(staff.attr("id"))
				linked := linkedStaff(staff, i == 0)
				s.elements(func(n *node, measure, voice int, time Ticks) {
					visit(scoreElement{n, i, place{own, voice, time}, place{linked, voice, time}, measure})
				})
			}
		}
	}
	return nil
}

func (s *staffMusic) elements(visit func(n *node, measure, voice int, time Ticks)) {
	var inside func(n *node, measure, voice int, time Ticks)
	inside = func(n *node, measure, voice int, time Ticks) {
		visit(n, measure, voice, time)
		for _, k := range n.kids {
			inside(k, measure, voice, time)
		}
	}
	i, end := 0, Ticks(0)
	for _, n := range s.node.kids {
		if i == len(s.measures) || n != s.measures[i].node { // a frame between the measures
			inside(n, i, 0, end)
			continue
		}
		m := s.measures[i]
		for _, k := range n.kids {
			if k.name != "voice" {
				inside(k, i, 0, m.start)
			}
		}
		for voice, v := range m.voices {
			for _, p := range v.pieces {
				if p.node != nil {
					inside(p.node, i, voice, m.start+p.at)
				}
			}
		}
		i, end = i+1, m.start+m.length
	}
}

// linkCount numbers linked elements that follow each other in one place, as
// MuseScore does.
type linkCount struct {
	last place
	n    int
}

func (c *linkCount) next(at place) int {
	if c.n++; at != c.last {
		c.last, c.n = at, 0
	}
	return c.n
}

func nameTag(id int) string { return fmt.Sprintf("<lid>%d</lid>", id) }

// nameLinks gives every set of linked elements a number. Links that lead
// nowhere stay as they are.
func (f *scoreFile) nameLinks() (*scoreFile, error) {
	type main struct {
		at place
		id int
	}
	type on struct{ score, staff int }
	mains := map[on][]main{}
	var changes []change
	var count linkCount
	id := 0
	err := f.elements(func(e scoreElement) {
		if tag := e.child("linkedMain"); tag != nil {
			id++
			count.next(e.at)
			mains[on{e.score, e.at.staff}] = append(mains[on{e.score, e.at.staff}], main{e.at, id})
			changes = append(changes, change{tag.start, tag.end, nameTag(id)})
			return
		}
		tag := e.child("linked")
		if tag == nil {
			return
		}
		at, score := e.from, 0
		if off := tag.child("location"); off != nil {
			move, _ := parseFraction(off.value("fractions"))
			at = place{at.staff + off.number("staves"), at.voice + off.number("voices"), at.time + move}
		}
		if tag.value("score") == "same" {
			score = e.score
		}
		list := mains[on{score, at.staff}]
		i := slices.IndexFunc(list, func(m main) bool { return m.at == at })
		n := count.next(at) + tag.number("indexDiff")
		if i >= 0 && i+n >= 0 && i+n < len(list) && list[i+n].at == at {
			changes = append(changes, change{tag.start, tag.end, nameTag(list[i+n].id)})
		}
	})
	if err != nil {
		return nil, err
	}
	return f.changed(changes)
}

// writeLinks turns numbers back into links. An element whose partners are all
// gone is no longer linked.
func (f *scoreFile) writeLinks() (*scoreFile, error) {
	sets := map[int][]scoreElement{}
	if err := f.elements(func(e scoreElement) {
		if e.child("lid") != nil {
			id := e.number("lid")
			sets[id] = append(sets[id], e)
		}
	}); err != nil {
		return nil, err
	}
	var changes []change
	var count linkCount
	numbers := map[int]int{} // by set: which one the main element is in its place
	err := f.elements(func(e scoreElement) {
		tag := e.child("lid")
		if tag == nil {
			return
		}
		id := e.number("lid")
		main := sets[id][0]
		switch {
		case len(sets[id]) == 1:
			changes = append(changes, f.remove(tag))
		case main.start == e.start:
			numbers[id] = count.next(e.at)
			changes = append(changes, change{tag.start, tag.end, "<linkedMain/>"})
		default:
			diff := numbers[id] - count.next(main.at)
			before := string(f.mscx[:tag.start])
			indent := before[len(strings.TrimRight(before, " ")):]
			changes = append(changes, change{tag.start, tag.end, e.linkTo(main, diff, "\n"+indent+"  ")})
		}
	})
	if err != nil {
		return nil, err
	}
	return f.changed(changes)
}

// joinCopies links what the copies of a staff have in common in some measures,
// from 0, where it isn't linked yet. It does so for each group of copies.
func (f *scoreFile) joinCopies(groups [][]*staffCopy, measures map[int]bool) (*scoreFile, error) {
	last, err := f.lastLink()
	if err != nil {
		return nil, err
	}
	j := &joiner{ids: map[*node]int{}, last: last}
	for _, copies := range groups {
		for _, c := range copies[1:] {
			if j.kinds = linkedKinds; c.score > 0 {
				j.kinds = append(slices.Clone(linkedKinds), ownKinds...)
			}
			for i := range measures {
				a, b := copies[0].old.measures[i], c.old.measures[i]
				for v := range min(len(a.voices), len(b.voices)) {
					theirs := b.voices[v].byTime()
					for at, nodes := range a.voices[v].byTime() {
						j.join(nodes, theirs[at])
					}
				}
			}
		}
	}
	var changes []change
	for n, id := range j.ids {
		if n.child("lid") == nil {
			at := n.start + strings.Index(f.raw(n), ">") + 1
			changes = append(changes, change{at, at, "\n              " + nameTag(id)})
		}
	}
	return f.changed(changes)
}

// lastLink returns the highest number that nameLinks gave.
func (f *scoreFile) lastLink() (int, error) {
	last := 0
	err := f.elements(func(e scoreElement) { last = max(last, e.number("lid")) })
	return last, err
}

// linkTo writes a link in MuseScore's layout. Margin starts each line.
func (e scoreElement) linkTo(main scoreElement, diff int, margin string) string {
	text := "<linked>"
	if main.score > 0 {
		text += margin + "<score>same</score>"
	}
	if off := main.at; off != e.from {
		text += margin + "<location>"
		if n := off.staff - e.from.staff; n != 0 {
			text += margin + fmt.Sprintf("  <staves>%d</staves>", n)
		}
		if n := off.voice - e.from.voice; n != 0 {
			text += margin + fmt.Sprintf("  <voices>%d</voices>", n)
		}
		if t := off.time - e.from.time; t != 0 {
			text += margin + "  <fractions>" + formatFraction(t) + "</fractions>"
		}
		text += margin + "  </location>"
	}
	if diff != 0 {
		text += margin + fmt.Sprintf("<indexDiff>%d</indexDiff>", diff)
	}
	return text + margin + "</linked>"
}

// linkedKinds are what MuseScore links between the places that show the same
// music. The last ones each staff of a score has for itself.
var (
	linkedKinds = []string{"Chord", "Rest", "Note", "Tuplet", "Tie", "Slur", "HairPin", "Dynamic", "StaffText",
		"Fermata", "Articulation", "Lyrics", "Fingering", "FiguredBass"}
	ownKinds = []string{"Clef", "KeySig", "TimeSig", "BarLine", "Tempo"}
)

// joiner gives numbers to elements that ought to be linked.
type joiner struct {
	kinds []string
	ids   map[*node]int
	last  int
}

func (v *voiceMusic) byTime() map[Ticks][]*node {
	found := map[Ticks][]*node{}
	for _, p := range v.pieces {
		if p.node != nil {
			found[p.at] = append(found[p.at], p.node)
		}
	}
	return found
}

// join pairs up elements of the same kind, and then what is in them.
func (j *joiner) join(a, b []*node) {
	used := map[*node]bool{}
	for _, x := range a {
		linked := slices.Contains(j.kinds, x.name)
		if !linked && x.name != "Spanner" {
			continue
		}
		i := slices.IndexFunc(b, func(y *node) bool {
			return !used[y] && x.name == y.name && x.attr("type") == y.attr("type") &&
				x.value("pitch") == y.value("pitch") && (x.child("next") == nil) == (y.child("next") == nil)
		})
		if i < 0 {
			continue
		}
		y := b[i]
		used[y] = true
		if linked {
			j.same(x, y)
		}
		j.join(x.kids, y.kids)
	}
}

func (j *joiner) same(x, y *node) {
	id := func(n *node) int { return max(j.ids[n], n.number("lid")) }
	both := max(id(x), id(y))
	if both == 0 {
		j.last++
		both = j.last
	}
	for _, n := range []*node{x, y} {
		if id(n) == 0 {
			j.ids[n] = both
		}
	}
}
