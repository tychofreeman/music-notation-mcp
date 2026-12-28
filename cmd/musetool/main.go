// Command musetool creates MuseScore scores from JSON descriptions, from the
// command line or as an MCP server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/tychofreeman/music-notation-mcp/core"
	"github.com/tychofreeman/music-notation-mcp/server"
)

const usage = `musetool creates MuseScore scores from JSON.

  musetool check SPEC                    validate a description
  musetool create SPEC -o OUT [--force]  build a .mscz or .musicxml score
  musetool render SCORE -o OUT [--force] export a score (pdf, png, mid, musicxml...)
  musetool mcp                           run the MCP server over stdin and stdout
  musetool mcp-config                    print the settings that connect Claude to musetool

SPEC is a JSON file, or - for stdin. --force replaces an existing file.
`

// usageError is a mistake in the command itself, not in a score.
type usageError struct{ error }

func main() {
	err := run(os.Args[1:], os.Stdin, os.Stdout)
	if err == nil {
		return
	}
	for _, line := range strings.Split(err.Error(), "\n") {
		fmt.Fprintln(os.Stderr, "error:", line)
	}
	if errors.As(err, &usageError{}) {
		fmt.Fprint(os.Stderr, "\n", usage)
		os.Exit(2)
	}
	os.Exit(1)
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return usageError{errors.New("no command given")}
	}
	command, args := args[0], args[1:]
	switch command {
	case "check":
		in, _, _, err := parseArgs(args, false)
		if err != nil {
			return err
		}
		description, err := read(in, stdin)
		if err != nil {
			return err
		}
		score, err := core.Parse(description)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, score.Summary())
	case "create":
		in, out, force, err := parseArgs(args, true)
		if err != nil {
			return err
		}
		description, err := read(in, stdin)
		if err != nil {
			return err
		}
		if err := core.Create(description, out, force); err != nil {
			return err
		}
		fmt.Fprintln(stdout, out)
	case "render":
		in, out, force, err := parseArgs(args, true)
		if err != nil {
			return err
		}
		made, err := core.Convert(in, out, force)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, strings.Join(made, "\n"))
	case "mcp":
		return server.Run(context.Background())
	case "mcp-config":
		return printConfig(stdout)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
	default:
		return usageError{fmt.Errorf("unknown command %q", command)}
	}
	return nil
}

// parseArgs reads one input path and, where the command writes a file, its
// flags. Flags can come before or after the input.
func parseArgs(args []string, writes bool) (in, out string, force bool, err error) {
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	if writes {
		flags.StringVar(&out, "o", "", "")
		flags.StringVar(&out, "out", "", "")
		flags.BoolVar(&force, "force", false, "")
	}
	var inputs []string
	for {
		if err := flags.Parse(args); err != nil {
			return "", "", false, usageError{err}
		}
		if flags.NArg() == 0 {
			break
		}
		inputs = append(inputs, flags.Arg(0))
		args = flags.Args()[1:]
	}
	if len(inputs) != 1 {
		return "", "", false, usageError{fmt.Errorf("expected one input file, got %d", len(inputs))}
	}
	if writes && out == "" {
		return "", "", false, usageError{errors.New("say where to write with -o")}
	}
	return inputs[0], out, force, nil
}

func read(path string, stdin io.Reader) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(stdin)
	}
	return os.ReadFile(path)
}

func printConfig(stdout io.Writer) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	type entry struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	config := map[string]map[string]entry{"mcpServers": {"musetool": {exe, []string{"mcp"}}}}
	e := json.NewEncoder(stdout)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	return e.Encode(config)
}
