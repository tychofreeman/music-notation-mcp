package core

import (
	"fmt"
	"regexp"
	"strings"
)

// Figure is one number of a figured bass, such as #6. Either part of it can be
// missing: a sharp alone means a raised third.
type Figure struct{ Prefix, Number, Suffix string }

var (
	figurePattern  = regexp.MustCompile(`^(##|#|bb|b|n)?([1-9])?([/+])?$`)
	figurePrefixes = map[string]string{"##": "double-sharp", "#": "sharp", "n": "natural", "b": "flat", "bb": "flat-flat"}
	figureSuffixes = map[string]string{"/": "slash", "+": "cross"}
)

// parseFigures reads "6 4-5 3": 6 over 4, then 5 over 3.
func parseFigures(text string) ([][]Figure, error) {
	var stacks [][]Figure
	for _, stack := range strings.Split(text, "-") {
		var figures []Figure
		for _, f := range strings.Fields(stack) {
			m := figurePattern.FindStringSubmatch(f)
			if m == nil || m[1] == "" && m[2] == "" || m[2] == "" && m[3] != "" {
				return nil, fmt.Errorf("bad figure %q (expected something like 6, #6, b7, n or 6+)", f)
			}
			if m[3] == "/" && m[2] != "5" { // MuseScore 3 prints a question mark
				return nil, fmt.Errorf("bad figure %q: only 5 can have a slash; write %s+ for a raised note", f, m[2])
			}
			figures = append(figures, Figure{m[1], m[2], m[3]})
		}
		if figures == nil {
			return nil, fmt.Errorf("fig=%s has an empty place", text)
		}
		stacks = append(stacks, figures)
	}
	return stacks, nil
}

// figures writes the figured bass for a note, before the note itself. Stacks
// that follow each other share its length equally.
func (w *partWriter) figures(n *plannedNote) {
	for _, stack := range n.Figures {
		w.open("figured-bass")
		for _, f := range stack {
			w.open("figure")
			if f.Prefix != "" {
				w.leaf("prefix", figurePrefixes[f.Prefix])
			}
			if f.Number != "" {
				w.leaf("figure-number", f.Number)
			}
			if f.Suffix != "" {
				w.leaf("suffix", figureSuffixes[f.Suffix])
			}
			w.close()
		}
		w.number("duration", int(n.length)/len(n.Figures))
		w.close()
	}
}
