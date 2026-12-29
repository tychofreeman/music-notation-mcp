package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tychofreeman/music-notation-mcp/core"
)

// What read prints, changed, is what edit takes.
func TestReadThenEdit(t *testing.T) {
	if _, err := core.FindMuseScore(); err != nil {
		t.Skip("MuseScore not installed")
	}
	dir := t.TempDir()
	score, changed := filepath.Join(dir, "score.mscz"), filepath.Join(dir, "changed.mscz")
	musetool := func(stdin string, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := run(args, strings.NewReader(stdin), &out); err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		return out.String()
	}
	musetool("", "create", example, "-o", score)
	if got := musetool("", "read", score); !strings.Contains(got, `"name": "Piano"`) {
		t.Errorf("read doesn't list the parts: %s", got)
	}
	text := musetool("", "read", score, "--part", "piano", "--staff", "2", "--measures", "1-2")
	first := strings.SplitN(text, `"measures": [`, 2)[1]
	first = strings.SplitN(first, `"`, 3)[1]
	edit := strings.Replace(text, `"`+first+`"`, `"G2:e A2:e"`, 1)
	musetool(edit, "edit", score, "-", "-o", changed)
	if got := musetool("", "read", changed, "--part", "Piano", "--staff", "2", "--measures", "1"); !strings.Contains(got, `"G2:e A2:e"`) {
		t.Errorf("the edit isn't there: %s", got)
	}
}

func TestReadUsage(t *testing.T) {
	for _, args := range []string{"read", "read a --measures x", "read a --measures 5-3", "edit a -o b", "edit a b"} {
		if err := run(strings.Fields(args), nil, &bytes.Buffer{}); !errors.As(err, &usageError{}) {
			t.Errorf("%q: got %v", args, err)
		}
	}
}

func TestMeasures(t *testing.T) {
	const score = "../../core/testdata/parts.mscz"
	out := filepath.Join(t.TempDir(), "out.mscz")
	for command, want := range map[string]string{
		"read " + score: `"tablature": "staff 2, which follows staff 1"`,
		"add-measures " + score + " --after 0 --count 2 --force -o " + out: "Added measures 1 to 2 in every part. The score now has 14",
		"remove-measures " + score + " --measures 10 --force -o " + out:    "These are gone too:\n  rehearsal mark B",
	} {
		var text bytes.Buffer
		if err := run(strings.Fields(command), nil, &text); err != nil || !strings.Contains(text.String(), want) {
			t.Errorf("%s gave %s, %v", command, text.String(), err)
		}
	}
	for _, args := range []string{"add-measures a -o b", "add-measures a --after 1", "remove-measures a -o b", "remove-measures a --measures x -o b"} {
		if err := run(strings.Fields(args), nil, &bytes.Buffer{}); !errors.As(err, &usageError{}) {
			t.Errorf("%q: got %v", args, err)
		}
	}
}
