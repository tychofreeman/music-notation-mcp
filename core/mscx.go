package core

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// node is an element of a MuseScore file. It remembers where it is in the
// file, so that an edit can leave everything around it exactly as it was.
type node struct {
	name       string
	attrs      []xml.Attr
	text       string // directly inside it
	kids       []*node
	start, end int
}

func parseNodes(src []byte) (*node, error) {
	d := xml.NewDecoder(bytes.NewReader(src))
	top := &node{}
	open := []*node{top}
	for {
		start := int(d.InputOffset())
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		inside := open[len(open)-1]
		switch t := token.(type) {
		case xml.StartElement:
			n := &node{name: t.Name.Local, attrs: slices.Clone(t.Attr), start: start}
			inside.kids = append(inside.kids, n)
			open = append(open, n)
		case xml.EndElement:
			inside.end = int(d.InputOffset())
			open = open[:len(open)-1]
		case xml.CharData:
			inside.text += string(t)
		}
	}
	if len(top.kids) == 0 {
		return nil, errors.New("it is empty")
	}
	return top.kids[0], nil
}

func (n *node) attr(name string) string {
	for _, a := range n.attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// child returns the element at a path of names, or nil.
func (n *node) child(path ...string) *node {
	for _, name := range path {
		if n == nil {
			return nil
		}
		i := slices.IndexFunc(n.kids, func(k *node) bool { return k.name == name })
		if i < 0 {
			return nil
		}
		n = n.kids[i]
	}
	return n
}

func (n *node) all(name string) []*node {
	if n == nil {
		return nil
	}
	var found []*node
	for _, k := range n.kids {
		if k.name == name {
			found = append(found, k)
		}
	}
	return found
}

// value returns the text at a path, or "" if there is none.
func (n *node) value(path ...string) string {
	if n = n.child(path...); n == nil {
		return ""
	}
	return strings.TrimSpace(n.text)
}

func (n *node) number(path ...string) int {
	i, _ := strconv.Atoi(n.value(path...))
	return i
}

// change replaces a stretch of a file.
type change struct {
	start, end int
	text       string
}

func applyChanges(src []byte, changes []change) []byte {
	slices.SortStableFunc(changes, func(a, b change) int { return cmp.Or(a.start-b.start, a.end-b.end) })
	var out bytes.Buffer
	at := 0
	for _, c := range changes {
		out.Write(src[at:c.start])
		out.WriteString(c.text)
		at = c.end
	}
	out.Write(src[at:])
	return out.Bytes()
}

// scoreFile is an existing score.
type scoreFile struct {
	mscz []byte // the whole file, or nil for a plain .mscx
	mscx []byte
	root *node // the Score element of the .mscx
}

func openScore(path string) (*scoreFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, scoreErrorf("can't read %s: %v", path, err)
	}
	f := &scoreFile{mscx: data}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mscx":
	case ".mscz":
		f.mscz = data
		if f.mscx, err = unpack(data); err != nil {
			return nil, scoreErrorf("can't read %s: %v", path, err)
		}
	default:
		return nil, scoreErrorf("the score must be a .mscz or .mscx file: %s", path)
	}
	if err := f.parse(); err != nil {
		return nil, scoreErrorf("can't read %s: %v", path, err)
	}
	return f, nil
}

func (f *scoreFile) parse() error {
	top, err := parseNodes(f.mscx)
	if err != nil {
		return err
	}
	if version := top.attr("version"); top.name != "museScore" || !strings.HasPrefix(version, "3.") {
		return fmt.Errorf("it isn't a MuseScore 3 file (its version is %q)", version)
	}
	if f.root = top.child("Score"); f.root == nil {
		return errors.New("there is no score in it")
	}
	return nil
}

func isScoreEntry(f *zip.File) bool {
	return strings.HasSuffix(f.Name, ".mscx") && !strings.Contains(f.Name, "/")
}

func unpack(mscz []byte) ([]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(mscz), int64(len(mscz)))
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(z.File, isScoreEntry)
	if i < 0 {
		return nil, errors.New("there is no .mscx in it")
	}
	r, err := z.File[i].Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// repack returns a .mscz with another .mscx in it, and all else as it was.
func repack(mscz, mscx []byte) ([]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(mscz), int64(len(mscz)))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	score := slices.IndexFunc(z.File, isScoreEntry)
	for i, f := range z.File {
		if i != score {
			if err := w.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		entry, err := w.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified})
		if err != nil {
			return nil, err
		}
		if _, err := entry.Write(mscx); err != nil {
			return nil, err
		}
	}
	err = w.Close()
	return out.Bytes(), err
}

// raw returns an element as it is in the file.
func (f *scoreFile) raw(n *node) string { return string(f.mscx[n.start:n.end]) }

// concertPitch reports whether the score is switched to show sounding pitch.
func (f *scoreFile) concertPitch() bool { return f.root.value("Style", "concertPitch") == "1" }

// scorePart is a part of an existing score.
type scorePart struct {
	number           int // from 1
	name, instrument string
	node             *node
	staves           []*node // what the part says about each staff, not its music
	transpose        Interval
	drums            bool
	tuning           Tuning // of its strings, if the file gives one
}

func (f *scoreFile) parts() []*scorePart {
	var parts []*scorePart
	for i, n := range f.root.all("Part") {
		in := n.child("Instrument")
		p := &scorePart{number: i + 1, node: n, staves: n.all("Staff"), instrument: in.value("trackName"),
			transpose: Interval{in.number("transposeDiatonic"), in.number("transposeChromatic")},
			drums:     in.value("useDrumset") == "1"}
		p.name = cmp.Or(in.value("longName"), n.value("trackName"), p.instrument, fmt.Sprintf("Part %d", i+1))
		for _, open := range in.child("StringData").all("string") {
			midi, _ := strconv.Atoi(strings.TrimSpace(open.text))
			sharps := []int{14, 21, 16, 23, 18, 13, 20, 15, 22, 17, 24, 19} // tonal pitch classes
			if pitch, ok := spelledPitch(midi, sharps[max(midi, 0)%12]); ok {
				p.tuning = append(p.tuning, pitch)
			}
		}
		parts = append(parts, p)
	}
	return parts
}

// part finds a part by name or number. An only part needs neither.
func (f *scoreFile) part(name string) (*scorePart, error) {
	name = strings.TrimSpace(name)
	parts := f.parts()
	var found []*scorePart
	for _, p := range parts {
		if strings.EqualFold(p.name, name) || name == "" && len(parts) == 1 {
			found = append(found, p)
		}
	}
	if n, err := strconv.Atoi(name); err == nil && found == nil && n >= 1 && n <= len(parts) {
		found = parts[n-1 : n]
	}
	if len(found) == 1 {
		return found[0], nil
	}
	var names []string
	for _, p := range parts {
		names = append(names, fmt.Sprintf("%d. %s", p.number, p.name))
	}
	list := strings.Join(names, ", ")
	switch {
	case name == "":
		return nil, scoreErrorf("say which part, by name or number: %s", list)
	case found != nil:
		return nil, scoreErrorf("more than one part is called %q; give its number: %s", name, list)
	}
	return nil, scoreErrorf("there is no part %q; the score has %s", name, list)
}

// music returns the element that holds a staff's measures. Staves count from 1
// within the part.
func (f *scoreFile) music(p *scorePart, staff int) (*node, error) {
	if staff < 1 || staff > len(p.staves) {
		return nil, scoreErrorf("%s has no staff %d; it has %d", p.name, staff, len(p.staves))
	}
	for _, s := range f.root.all("Staff") {
		if s.attr("id") == p.staves[staff-1].attr("id") {
			return s, nil
		}
	}
	return nil, scoreErrorf("the file has no music for %s", p.name)
}
