package core

import (
	"fmt"
	"slices"
	"strings"
)

// formatMeasure writes a measure the way parseMeasure reads it.
func formatMeasure(voices [][]Event) string {
	var texts []string
	for _, events := range voices {
		var tokens []string
		for i := range events {
			tokens = append(tokens, events[i].String())
		}
		texts = append(texts, strings.Join(tokens, " "))
	}
	return strings.Join(texts, " | ")
}

// String writes a note, chord or rest as a description does.
func (e *Event) String() string {
	if e.WholeMeasure {
		return "R"
	}
	var names []string
	for _, p := range e.Pitches {
		names = append(names, p.String())
	}
	var b strings.Builder
	if e.SlurOpen {
		b.WriteString("(")
	}
	switch len(names) {
	case 0:
		b.WriteString("r")
	case 1:
		b.WriteString(names[0])
	default:
		b.WriteString("[" + strings.Join(names, " ") + "]")
	}
	b.WriteString(":" + valueLetter(e.NoteType) + strings.Repeat(".", e.Dots) + e.Tuplet.String())
	if e.Tied {
		b.WriteString("~")
	}
	if marks := e.markings(); len(marks) > 0 {
		b.WriteString("{" + strings.Join(marks, ",") + "}")
	}
	if e.SlurClose {
		b.WriteString(")")
	}
	return b.String()
}

func (e *Event) markings() []string {
	marks := slices.Clone(e.Articulations)
	add := func(prefix, value string) {
		if value != "" {
			marks = append(marks, prefix+value)
		}
	}
	add("", e.Grace)
	add("clef=", e.Clef)
	add("", e.Dynamic)
	add("", e.Hairpin)
	if e.HairpinEnd {
		add("", "!")
	}
	if e.Fermata {
		add("", "ferm")
	}
	add("finger=", e.Finger)
	add("lyric=", e.Lyric)
	add("text=", e.Text)
	add("fig=", formatFigures(e.Figures))
	add("string=", strings.Trim(fmt.Sprint(e.StringChoice), "[]"))
	return marks
}

// formatFigures writes figured bass as parseFigures reads it.
func formatFigures(stacks [][]Figure) string {
	var texts []string
	for _, stack := range stacks {
		var figures []string
		for _, f := range stack {
			figures = append(figures, f.Prefix+f.Number+f.Suffix)
		}
		texts = append(texts, strings.Join(figures, " "))
	}
	return strings.Join(texts, "-")
}

// String writes a tuplet as parseTuplet reads it, or "" for no tuplet.
func (t Tuplet) String() string {
	switch {
	case t == Tuplet{}:
		return ""
	case t.Unit == "" && t.Normal == usualNormal[t.Actual]:
		return fmt.Sprintf("/%d", t.Actual)
	}
	return fmt.Sprintf("/%d:%d%s", t.Actual, t.Normal, t.Unit)
}

// valueLetter returns the letter for a note value such as "quarter", or "".
func valueLetter(name string) string {
	for letter, value := range noteValues {
		if value.name == name {
			return letter
		}
	}
	return ""
}
