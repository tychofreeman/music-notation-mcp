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

const instructions = "Creates MuseScore files from a JSON score description. Call score_format before " +
	"writing your first score. create_score validates the whole score, reports every " +
	"problem at once, and returns a picture of the result: look at it before saying the " +
	"score is done. Once the user has edited a score in MuseScore, that file is the " +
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
	s := mcp.NewServer(&mcp.Implementation{Name: "musetool", Version: "0.3.0"},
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
