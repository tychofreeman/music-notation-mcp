// Package server offers musetool to Claude over MCP. All the work happens in
// package core.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tychofreeman/music-notation-mcp/core"
)

const maxPages = 4 // preview images returned by one call

const instructions = "Creates and edits MuseScore files. To create one, write a JSON score description: call " +
	"score_format first. create_score validates the whole score, reports every " +
	"problem at once, and returns a picture of the result: look at it before saying the " +
	"score is done. To change notes in an existing score, use read_score and then edit_score, which " +
	"keep everything else in the file; never create the score again. edit_score also changes chord symbols, tempos and line breaks. To make it longer or shorter, use " +
	"add_measures and remove_measures. Linked tablature and separate parts follow every change. " +
	"Notes are always at sounding pitch, also " +
	"for transposing instruments such as saxophones. A score that the user has edited in MuseScore is the " +
	"master copy, so never set overwrite unless the user asked for it to be replaced."

type formatInput struct{}

type checkInput struct {
	Score map[string]any `json:"score" jsonschema:"Score description; see score_format."`
}

type createInput struct {
	Score     map[string]any `json:"score" jsonschema:"Score description; see score_format."`
	Path      string         `json:"path" jsonschema:"File path. A bare name such as 'waltz.mscz' goes in the user's MuseScore scores folder."`
	Overwrite bool           `json:"overwrite,omitempty" jsonschema:"Replace an existing file. Only when the user asked for that."`
}

type viewInput struct {
	Path      string `json:"path" jsonschema:"File path. A bare name such as 'waltz.mscz' is looked up in the user's MuseScore scores folder."`
	FirstPage *int   `json:"first_page,omitempty" jsonschema:"First page to show. Defaults to 1."`
}

type exportInput struct {
	Path      string `json:"path" jsonschema:"The score to export. A bare name is looked up in the user's MuseScore scores folder."`
	Output    string `json:"output" jsonschema:"File to write. A bare name goes in the user's MuseScore scores folder."`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"Replace an existing file. Only when the user asked for that."`
}

// New returns the MCP server with all its tools.
func New() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "musetool", Version: "0.6.0"},
		&mcp.ServerOptions{Instructions: instructions})
	addTool(s, "score_format", true,
		"How to write a score description: fields, note syntax, and an example. Read this before writing a score.",
		func(formatInput) ([]mcp.Content, error) { return text(core.Format), nil })
	addTool(s, "check_score", true,
		"Validate a score description without writing anything. Lists every problem.",
		checkScore)
	addTool(s, "create_score", false,
		"Create a new .mscz score (or .musicxml) and return pictures of its pages. "+
			"Refuses to replace an existing file unless overwrite is true.",
		createScore)
	addTool(s, "view_score", true,
		"Show pictures of an existing score's pages, up to 4 at a time.",
		viewScore)
	addTool(s, "export_score", false,
		"Export a score. The output's extension picks the format: .pdf, .png, .svg, "+
			".mid, .mp3, .wav, .musicxml or .mscz. PNG and SVG make one file per page.",
		exportScore)
	addTool(s, "read_score", true,
		"Read an existing .mscz score. Without a part, lists the parts, keys, times, tempos and line breaks. With a part, gives its "+
			"measures in the notation that score_format explains, at sounding pitch, with the chord symbols above them, and says what the notation leaves out.",
		readScore)
	addTool(s, "edit_score", false,
		"Change an existing .mscz score, and keep everything else in the file. Replaces whole measures of one part, "+
			"the chord symbols above them, or tempos and line breaks of the whole score, in any combination. "+
			"Read the measures with read_score first: markings that aren't in the new text are removed. "+
			"Chord symbols stay when only the notes change. "+
			"Writes a new file, or the score itself if output is the same path and overwrite is true. "+
			"Reports every problem at once, and then writes nothing. Look at the result with view_score.",
		editScore)
	addTool(s, "add_measures", false,
		"Add empty measures to every part of an existing .mscz score, after a given measure. Fill them with edit_score. "+
			"Ties across that place are removed and reported; slurs, hairpins and endings grow with the score.",
		addMeasures)
	addTool(s, "remove_measures", false,
		"Remove measures from every part of an existing .mscz score. The key, time, clef and tempo in force stay. "+
			"Reports what else went with them, such as repeats and rehearsal marks.",
		removeMeasures)
	return s
}

// Run serves over stdin and stdout until the client disconnects.
func Run(ctx context.Context) error { return New().Run(ctx, &mcp.StdioTransport{}) }

// addTool registers a tool. Its errors reach the model as readable text.
func addTool[In any](s *mcp.Server, name string, readOnly bool, description string, run func(In) ([]mcp.Content, error)) {
	closedWorld, destructive := false, !readOnly
	tool := &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{
		ReadOnlyHint: readOnly, DestructiveHint: &destructive, OpenWorldHint: &closedWorld}}
	mcp.AddTool(s, tool, func(_ context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		content, err := run(in)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: content}, nil, nil
	})
}

func text(s string) []mcp.Content { return []mcp.Content{&mcp.TextContent{Text: s}} }

func checkScore(in checkInput) ([]mcp.Content, error) {
	description, err := json.Marshal(in.Score)
	if err != nil {
		return nil, err
	}
	score, err := core.Parse(description)
	if err != nil {
		return nil, err
	}
	return text(score.Summary()), nil
}

func createScore(in createInput) ([]mcp.Content, error) {
	description, err := json.Marshal(in.Score)
	if err != nil {
		return nil, err
	}
	path, err := resolve(in.Path)
	if err != nil {
		return nil, err
	}
	if err := core.Create(description, path, in.Overwrite); err != nil {
		return nil, err
	}
	content := text("Created " + path)
	pictures, err := pages(path, 1)
	if err != nil { // the score itself is fine
		return append(content, text("No preview: "+err.Error())...), nil
	}
	return append(content, pictures...), nil
}

func viewScore(in viewInput) ([]mcp.Content, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return nil, err
	}
	first := 1
	if in.FirstPage != nil {
		first = *in.FirstPage
	}
	return pages(path, first)
}

func exportScore(in exportInput) ([]mcp.Content, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return nil, err
	}
	output, err := resolve(in.Output)
	if err != nil {
		return nil, err
	}
	made, err := core.Convert(path, output, in.Overwrite)
	if err != nil {
		return nil, err
	}
	return text("Exported " + strings.Join(made, ", ")), nil
}

// pages returns pictures of a score, starting at page first.
func pages(path string, first int) ([]mcp.Content, error) {
	all, err := core.Preview(path)
	if err != nil {
		return nil, err
	}
	if first < 1 || first > len(all) {
		return nil, fmt.Errorf("there is no page %d; the score has %d", first, len(all))
	}
	last := min(first+maxPages-1, len(all))
	content := text(fmt.Sprintf("Showing pages %d to %d of %d.", first, last, len(all)))
	for _, page := range all[first-1 : last] {
		content = append(content, &mcp.ImageContent{Data: page, MIMEType: "image/png"})
	}
	return content, nil
}

// resolve turns a path from Claude into a full one. Relative paths start in
// the scores folder, which is MuseScore 3's default unless MUSETOOL_DIR is set.
func resolve(path string) (string, error) {
	path, err := expandHome(path)
	if err != nil || filepath.IsAbs(path) {
		return path, err
	}
	folder := os.Getenv("MUSETOOL_DIR")
	if folder == "" {
		folder = "~/Documents/MuseScore3/Scores"
	}
	if folder, err = expandHome(folder); err != nil {
		return "", err
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(folder, path), nil
}

func expandHome(path string) (string, error) {
	rest, ok := strings.CutPrefix(path, "~")
	if !ok || rest != "" && !os.IsPathSeparator(rest[0]) {
		return path, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, rest), err
}

type readInput struct {
	Path  string `json:"path" jsonschema:"File path. A bare name such as 'waltz.mscz' is looked up in the user's MuseScore scores folder."`
	Part  string `json:"part,omitempty" jsonschema:"Name or number of the part to read. Leave out for an overview of the score."`
	Staff int    `json:"staff,omitempty" jsonschema:"Which staff, from 1 at the top. Only for a part with several, such as a piano."`
	First int    `json:"first_measure,omitempty" jsonschema:"Defaults to the first. Measures count from 1 and include a pickup."`
	Last  int    `json:"last_measure,omitempty" jsonschema:"Defaults to the last."`
}

type editInput struct {
	Path      string `json:"path" jsonschema:"The score to edit. A bare name is looked up in the user's MuseScore scores folder."`
	Output    string `json:"output" jsonschema:"File to write. A bare name goes in the user's MuseScore scores folder."`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"Replace an existing file, such as the score itself. Only when the user asked for that."`
	editFields
}

// editFields is what goes on to core.
type editFields struct {
	Part     string       `json:"part,omitempty" jsonschema:"Name or number of the part to change. Needed for measures and chords."`
	Staff    int          `json:"staff,omitempty" jsonschema:"Which staff, from 1 at the top. Only for a part with several, such as a piano."`
	First    int          `json:"first_measure,omitempty" jsonschema:"The measure that the first entry of measures and of chords is for. Measures count from 1 and include a pickup."`
	Measures []*string    `json:"measures,omitempty" jsonschema:"The new measures, one string each, in the notation of score_format and at sounding pitch. null leaves a measure as it is."`
	Chords   []*string    `json:"chords,omitempty" jsonschema:"The new chord symbols, one string for each measure, such as 'G' or 'Am7:h D7:h', at sounding pitch. An empty string removes them, and null leaves a measure as it is."`
	Changes  []markChange `json:"changes,omitempty" jsonschema:"Tempos and line breaks to change, for the whole score. These need no part."`
}

type markChange struct {
	Measure   int      `json:"measure" jsonschema:"Measures count from 1 and include a pickup."`
	Tempo     *float64 `json:"tempo,omitempty" jsonschema:"Quarter notes a minute from the start of this measure. 0 removes the number."`
	TempoText *string  `json:"tempo_text,omitempty" jsonschema:"Words for the tempo, such as Andante. An empty string removes them."`
	LineBreak *bool    `json:"line_break,omitempty" jsonschema:"Whether a new line of music starts after this measure."`
}

func readScore(in readInput) ([]mcp.Content, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return nil, err
	}
	var found any
	if in.Part == "" && in.Staff == 0 && in.First == 0 && in.Last == 0 {
		found, err = core.Describe(path)
	} else {
		found, err = core.ReadPart(path, in.Part, in.Staff, in.First, in.Last)
	}
	if err != nil {
		return nil, err
	}
	written, err := core.JSON(found)
	return text(written), err
}

func editScore(in editInput) ([]mcp.Content, error) {
	path, err := resolve(in.Path)
	if err != nil {
		return nil, err
	}
	output, err := resolve(in.Output)
	if err != nil {
		return nil, err
	}
	edit, err := json.Marshal(in.editFields)
	if err != nil {
		return nil, err
	}
	result, err := core.EditPart(path, edit, output, in.Overwrite)
	if err != nil {
		return nil, err
	}
	return text(result.Summary()), nil
}

type addInput struct {
	Path      string `json:"path" jsonschema:"The score to change. A bare name is looked up in the user's MuseScore scores folder."`
	After     int    `json:"after_measure" jsonschema:"The new measures come after this one. 0 puts them at the start. Measures count from 1 and include a pickup."`
	Count     int    `json:"count" jsonschema:"How many measures to add."`
	Output    string `json:"output" jsonschema:"File to write. A bare name goes in the user's MuseScore scores folder."`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"Replace an existing file, such as the score itself. Only when the user asked for that."`
}

type removeInput struct {
	Path      string `json:"path" jsonschema:"The score to change. A bare name is looked up in the user's MuseScore scores folder."`
	First     int    `json:"first_measure" jsonschema:"The first measure to remove. Measures count from 1 and include a pickup."`
	Last      int    `json:"last_measure" jsonschema:"The last measure to remove; the same as the first for only one."`
	Output    string `json:"output" jsonschema:"File to write. A bare name goes in the user's MuseScore scores folder."`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"Replace an existing file, such as the score itself. Only when the user asked for that."`
}

func addMeasures(in addInput) ([]mcp.Content, error) {
	return changeMeasures(in.Path, in.Output, func(path, output string) (*core.MeasuresResult, error) {
		return core.AddMeasures(path, in.After, in.Count, output, in.Overwrite)
	})
}

func removeMeasures(in removeInput) ([]mcp.Content, error) {
	return changeMeasures(in.Path, in.Output, func(path, output string) (*core.MeasuresResult, error) {
		return core.RemoveMeasures(path, in.First, in.Last, output, in.Overwrite)
	})
}

func changeMeasures(path, output string, change func(path, output string) (*core.MeasuresResult, error)) ([]mcp.Content, error) {
	path, err := resolve(path)
	if err != nil {
		return nil, err
	}
	if output, err = resolve(output); err != nil {
		return nil, err
	}
	result, err := change(path, output)
	if err != nil {
		return nil, err
	}
	return text(result.Summary()), nil
}
