package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const example = "../../examples/evening-study.json"

func TestCreateAcceptsFlagsInAnyOrder(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "1.musicxml"), filepath.Join(dir, "2.musicxml")
	var out bytes.Buffer
	if err := run([]string{"create", example, "-o", first}, nil, &out); err != nil {
		t.Fatal(err)
	}
	description, err := os.ReadFile(example)
	if err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"create", "--out", second, "-"}, bytes.NewReader(description), &out); err != nil {
		t.Fatal(err)
	}
	if want := first + "\n" + second + "\n"; out.String() != want {
		t.Errorf("printed %q, want %q", out.String(), want)
	}
	if err := run([]string{"create", example, "-o", first}, nil, &out); err == nil {
		t.Error("replaced a file without --force")
	}
	if err := run([]string{"create", example, "-o", first, "--force"}, nil, &out); err != nil {
		t.Error(err)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range []string{"", "play x", "check", "check a b", "check a --force", "create a", "create a -o"} {
		if err := run(strings.Fields(args), nil, &bytes.Buffer{}); !errors.As(err, &usageError{}) {
			t.Errorf("%q: got %v", args, err)
		}
	}
}

func TestConfigPointsAtThisProgram(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"mcp-config"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	var config struct {
		MCPServers map[string]struct {
			Command string
			Args    []string
		}
	}
	if err := json.Unmarshal(out.Bytes(), &config); err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	if got := config.MCPServers["musetool"]; got.Command != exe || len(got.Args) != 1 || got.Args[0] != "mcp" {
		t.Errorf("got %+v", got)
	}
}

// Runs the real program over stdin and stdout, the way Claude does.
func TestServesOverStdio(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "musetool.exe")
	if out, err := exec.Command("go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(context.Background(), &mcp.CommandTransport{Command: exec.Command(exe, "mcp")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "score_format"})
	if err != nil || r.IsError {
		t.Errorf("score_format failed: %v %+v", err, r)
	}
	if err := session.Close(); err != nil {
		t.Errorf("the server didn't stop cleanly: %v", err)
	}
}
