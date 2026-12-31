package server

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tychofreeman/music-notation-mcp/core"
)

type args = map[string]any

// connect returns a client of the server, with bare file names going in a
// temporary folder.
func connect(t *testing.T) (*mcp.ClientSession, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MUSETOOL_DIR", dir)
	clientEnd, serverEnd := mcp.NewInMemoryTransports()
	if _, err := New().Connect(context.Background(), serverEnd, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(context.Background(), clientEnd, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session, dir
}

// call returns a tool's text and pictures, and whether it reported an error.
func call(t *testing.T, s *mcp.ClientSession, tool string, a args) (text string, pictures int, failed bool) {
	t.Helper()
	r, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: a})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range r.Content {
		switch c := c.(type) {
		case *mcp.TextContent:
			text += c.Text + "\n"
		case *mcp.ImageContent:
			pictures++
			if !bytes.HasPrefix(c.Data, []byte("\x89PNG")) {
				t.Error("a picture isn't a PNG")
			}
		}
	}
	return text, pictures, r.IsError
}

func exampleScore(t *testing.T) (score args) {
	t.Helper()
	data, err := os.ReadFile("../examples/evening-study.json")
	if err == nil {
		err = json.Unmarshal(data, &score)
	}
	if err != nil {
		t.Fatal(err)
	}
	return score
}

func needsMuseScore(t *testing.T) {
	t.Helper()
	if _, err := core.FindMuseScore(); err != nil {
		t.Skip("MuseScore not installed")
	}
}

func TestToolsAndFormat(t *testing.T) {
	s, _ := connect(t)
	tools, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if want := ([]string{"add_measures", "check_score", "create_score", "edit_score", "export_score", "read_score", "remove_measures", "score_format", "view_score"}); !slices.Equal(names, want) {
		t.Errorf("got tools %q", names)
	}
	if text, _, failed := call(t, s, "score_format", args{}); failed || !strings.Contains(text, "pitch:duration") {
		t.Errorf("score_format gave %q", text)
	}
	if text, _, failed := call(t, s, "check_score", args{"score": exampleScore(t)}); failed || !strings.Contains(text, "OK: 3 staves, 10 measures") {
		t.Errorf("check_score gave %q", text)
	}
}

func TestEveryProblemReachesTheModel(t *testing.T) {
	s, dir := connect(t)
	bad := args{"parts": []any{args{"name": "Cello", "measures": []string{"C3:q", "H3:w", "C3:w C3:q"}}}}
	for tool, a := range map[string]args{
		"check_score":  {"score": bad},
		"create_score": {"score": bad, "path": "bad.mscz"},
	} {
		text, _, failed := call(t, s, tool, a)
		if !failed {
			t.Errorf("%s accepted a bad score", tool)
		}
		for _, want := range []string{"measure 1", "measure 2", "measure 3"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s doesn't mention %s: %s", tool, want, text)
			}
		}
	}
	if files, _ := os.ReadDir(dir); len(files) > 0 {
		t.Errorf("wrote %v", files)
	}
}

func TestCreateViewExport(t *testing.T) {
	needsMuseScore(t)
	s, dir := connect(t)
	create := args{"score": exampleScore(t), "path": "study.mscz"}
	export := args{"path": "study.mscz", "output": "study.pdf"}
	if text, pictures, failed := call(t, s, "create_score", create); failed || pictures == 0 {
		t.Fatalf("create_score gave %d pictures and %q", pictures, text)
	}
	if text, pictures, failed := call(t, s, "view_score", args{"path": "study.mscz"}); failed || pictures == 0 {
		t.Errorf("view_score gave %d pictures and %q", pictures, text)
	}
	if text, _, failed := call(t, s, "export_score", export); failed {
		t.Errorf("export_score failed: %s", text)
	}
	if pdf, _ := os.ReadFile(filepath.Join(dir, "study.pdf")); !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Error("the export isn't a PDF")
	}
	for _, c := range []struct {
		tool, want string
		args       args
	}{
		{"create_score", "already exists", create},
		{"export_score", "already exists", export},
		{"view_score", "no such file", args{"path": "nope.mscz"}},
		{"view_score", "there is no page 9", args{"path": "study.mscz", "first_page": 9}},
	} {
		if text, _, failed := call(t, s, c.tool, c.args); !failed || !strings.Contains(text, c.want) {
			t.Errorf("%s: want an error with %q, got %q", c.tool, c.want, text)
		}
	}
}

func TestOverwriteOnlyWhenAsked(t *testing.T) {
	needsMuseScore(t)
	s, dir := connect(t)
	mine := filepath.Join(dir, "mine.mscz")
	if err := os.WriteFile(mine, []byte("edited by hand"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := args{"score": exampleScore(t), "path": mine}
	_, _, failed := call(t, s, "create_score", a)
	if data, _ := os.ReadFile(mine); !failed || string(data) != "edited by hand" {
		t.Error("replaced a file without being asked")
	}
	a["overwrite"] = true
	text, _, failed := call(t, s, "create_score", a)
	if data, _ := os.ReadFile(mine); failed || !bytes.HasPrefix(data, []byte("PK")) {
		t.Errorf("didn't replace the file: %s", text)
	}
}

func TestReadAndEdit(t *testing.T) {
	needsMuseScore(t)
	s, _ := connect(t)
	sax := args{"parts": []any{args{"name": "Baritone Saxophone", "clef": "treble", "measures": []string{"D3:w", "E3:w", "F3:w"}}}}
	if text, _, failed := call(t, s, "create_score", args{"score": sax, "path": "sax.mscz"}); failed {
		t.Fatal(text)
	}
	if text, _, failed := call(t, s, "read_score", args{"path": "sax.mscz"}); failed || !strings.Contains(text, "a sounding C4 is printed as A5") {
		t.Errorf("read_score gave %q", text)
	}
	edit := args{"path": "sax.mscz", "part": "1", "first_measure": 1, "measures": []any{"C3:q E3:q D3:q G3:q", nil, "D3:w{>,!}"}, "output": "sax.mscz"}
	if text, _, failed := call(t, s, "edit_score", edit); !failed || !strings.Contains(text, "already exists") {
		t.Errorf("replaced the score without being asked: %q", text)
	}
	edit["overwrite"] = true
	if text, _, failed := call(t, s, "edit_score", edit); failed || !strings.Contains(text, "Changed Baritone Saxophone in measures 1, 3") {
		t.Errorf("edit_score gave %q", text)
	}
	text, _, failed := call(t, s, "read_score", args{"path": "sax.mscz", "first_measure": 1})
	for _, want := range []string{`"C3:q E3:q D3:q G3:q"`, `"E3:w"`, `"D3:w{>,!}"`} {
		if failed || !strings.Contains(text, want) {
			t.Errorf("read_score doesn't give %s: %s", want, text)
		}
	}
	edit["measures"] = []any{"D3:h", "E3:w E3:q"}
	if text, _, failed := call(t, s, "edit_score", edit); !failed || !strings.Contains(text, "measure 1") || !strings.Contains(text, "measure 2") {
		t.Errorf("edit_score doesn't give every problem: %q", text)
	}
}

func TestAddAndRemoveMeasures(t *testing.T) {
	needsMuseScore(t)
	s, _ := connect(t)
	cello := args{"parts": []any{args{"name": "Cello", "clef": "bass", "measures": []string{"D3:w", "E3:w", "F3:w"}}}}
	if text, _, failed := call(t, s, "create_score", args{"score": cello, "path": "cello.mscz"}); failed {
		t.Fatal(text)
	}
	add := args{"path": "cello.mscz", "after_measure": 3, "count": 2, "output": "cello.mscz"}
	if text, _, failed := call(t, s, "add_measures", add); !failed || !strings.Contains(text, "already exists") {
		t.Errorf("replaced the score without being asked: %q", text)
	}
	add["overwrite"] = true
	if text, _, failed := call(t, s, "add_measures", add); failed || !strings.Contains(text, "Added measures 4 to 5") || !strings.Contains(text, "now has 5 measures") {
		t.Errorf("add_measures gave %q", text)
	}
	remove := args{"path": "cello.mscz", "first_measure": 1, "last_measure": 1, "output": "shorter.mscz"}
	if text, _, failed := call(t, s, "remove_measures", remove); failed || !strings.Contains(text, "Removed measure 1 ") {
		t.Errorf("remove_measures gave %q", text)
	}
	text, _, failed := call(t, s, "read_score", args{"path": "shorter.mscz", "part": "Cello"})
	if failed || !strings.Contains(strings.Join(strings.Fields(text), " "), `[ "E3:w", "F3:w", "R", "R" ]`) {
		t.Errorf("read_score gave %s", text)
	}
}

func TestEditMarks(t *testing.T) {
	needsMuseScore(t)
	s, _ := connect(t)
	cello := args{"tempo": 80, "parts": []any{args{"name": "Cello", "clef": "bass", "measures": []string{"D3:w", "E3:w", "F3:w"}, "chords": []string{"Dm", "Am7:h E7"}}},
		"changes": []any{args{"measure": 2, "line_break": true}}}
	if text, _, failed := call(t, s, "create_score", args{"score": cello, "path": "cello.mscz"}); failed {
		t.Fatal(text)
	}
	// Without a part, or measures.
	edit := args{"path": "cello.mscz", "output": "2.mscz", "changes": []any{args{"measure": 1, "tempo": 66, "tempo_text": "Adagio"}, args{"measure": 2, "line_break": false}}}
	if text, _, failed := call(t, s, "edit_score", edit); failed || !strings.Contains(text, "Changed the tempo in measure 1. Changed the line breaks in measure 2.") {
		t.Errorf("edit_score gave %q", text)
	}
	edit = args{"path": "2.mscz", "output": "3.mscz", "part": "Cello", "first_measure": 1, "chords": []any{nil, "", "F:h G7"}}
	if text, _, failed := call(t, s, "edit_score", edit); failed || !strings.Contains(text, "Changed the chord symbols of Cello in measures 2, 3.") {
		t.Errorf("edit_score gave %q", text)
	}
	overview, _, _ := call(t, s, "read_score", args{"path": "3.mscz"})
	if !strings.Contains(overview, `"tempo": 66`) || !strings.Contains(overview, `"tempo_text": "Adagio"`) || strings.Contains(overview, "line_break") {
		t.Errorf("read_score gave %s", overview)
	}
	text, _, _ := call(t, s, "read_score", args{"path": "3.mscz", "part": "Cello"})
	if !strings.Contains(strings.Join(strings.Fields(text), " "), `"chords": [ "Dm", "", "F:h G7" ]`) {
		t.Errorf("read_score gave %s", text)
	}
}
