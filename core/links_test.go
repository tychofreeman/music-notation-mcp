package core

import (
	"strings"
	"testing"
)

// partsFile was saved by MuseScore 3.2.3 after File > Parts > Generate there,
// which only works with its window open. It has a sax, a piano, a guitar with
// linked tablature, a bass in tablature only, and drums.
const partsFile = "testdata/parts.mscz"

// Giving links names and turning them back must give what MuseScore wrote.
func TestLinksComeBack(t *testing.T) {
	f, err := openScore(partsFile)
	if err != nil {
		t.Fatal(err)
	}
	f, err = f.withoutMultiRests()
	if err != nil {
		t.Fatal(err)
	}
	named, err := f.nameLinks()
	if err != nil {
		t.Fatal(err)
	}
	if text := string(named.mscx); strings.Contains(text, "<linked>") || strings.Contains(text, "<linkedMain/>") {
		t.Error("some links have no name")
	}
	back, err := named.writeLinks()
	if err != nil {
		t.Fatal(err)
	}
	want, got := strings.Split(string(f.mscx), "\n"), strings.Split(string(back.mscx), "\n")
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("line %d differs:\n got %s\nwant %s", i+1, strings.Join(got[max(0, i-4):min(len(got), i+5)], "\n"), strings.Join(want[max(0, i-4):min(len(want), i+5)], "\n"))
		}
	}
}
