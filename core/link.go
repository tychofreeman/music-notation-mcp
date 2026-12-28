package core

import (
	"fmt"
	"regexp"
	"strings"
)

// linkable matches the start of each element that MuseScore links between two
// staves showing the same music.
var linkable = regexp.MustCompile(`<(?:Chord|Note|Rest|Tuplet|Tie)>`)

// linkStaves edits a file that MuseScore 3 wrote (.mscx) so that the staff
// numbered main and the one after it, which must hold the same notes, are
// linked: changing a note in one then changes it in the other. MusicXML has no
// way to ask for this.
func linkStaves(mscx string, main int) (string, error) {
	tab := main + 1
	for _, s := range [][2]int{{main, tab}, {tab, main}} {
		// The first mention of a staff describes it. The second holds its music.
		start := fmt.Sprintf(`<Staff id="%d">`, s[0])
		mscx = strings.Replace(mscx, start, start+fmt.Sprintf(`<linkedTo>%d</linkedTo>`, s[1]), 1)
	}
	mainStart, mainEnd := musicOf(mscx, main)
	tabStart, tabEnd := musicOf(mscx, tab)
	if mainStart < 0 || tabStart < mainEnd {
		return "", scoreErrorf("couldn't link the tablature: MuseScore's file isn't laid out as expected")
	}
	mainMusic, tabMusic := mscx[mainStart:mainEnd], mscx[tabStart:tabEnd]
	if strings.Join(linkable.FindAllString(mainMusic, -1), "") != strings.Join(linkable.FindAllString(tabMusic, -1), "") {
		return "", scoreErrorf("couldn't link the tablature: MuseScore read its notes differently from the standard staff")
	}
	return mscx[:mainStart] + linkable.ReplaceAllString(mainMusic, "$0<linkedMain/>") +
		mscx[mainEnd:tabStart] + linkable.ReplaceAllString(tabMusic, "$0<linked></linked>") +
		mscx[tabEnd:], nil
}

// musicOf finds the second element for a staff, or returns -1, -1.
func musicOf(mscx string, staff int) (start, end int) {
	tag := fmt.Sprintf(`<Staff id="%d">`, staff)
	first := strings.Index(mscx, tag)
	last := strings.LastIndex(mscx, tag)
	if first == last {
		return -1, -1
	}
	size := strings.Index(mscx[last:], "</Staff>")
	if size < 0 {
		return -1, -1
	}
	return last, last + size
}
