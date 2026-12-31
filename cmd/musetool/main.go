// Command musetool creates and edits MuseScore scores, from the command line or
// as an MCP server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/tychofreeman/music-notation-mcp/core"
	"github.com/tychofreeman/music-notation-mcp/server"
)

const usage = `musetool creates and edits MuseScore scores.

  musetool check SPEC                    validate a description
  musetool create SPEC -o OUT [--force]  build a .mscz or .musicxml score
  musetool render SCORE -o OUT [--force] export a score (pdf, png, mid, musicxml...)
  musetool read SCORE                    list a score's parts
  musetool read SCORE --part NAME [--staff N] [--measures 5-8]
                                         write a part's measures as JSON
  musetool edit SCORE EDIT -o OUT [--force]
                                         change a part's measures or chord symbols,
                                         or the score's tempos and line breaks
  musetool add-measures SCORE --after N [--count N] -o OUT [--force]
                                         add empty measures to every part
  musetool remove-measures SCORE --measures 5-8 -o OUT [--force]
                                         remove measures from every part
  musetool mcp                           run the MCP server over stdin and stdout
  musetool mcp-config                    print the settings that connect Claude to musetool

SPEC is a JSON file, or - for stdin. EDIT is too, in the form that read writes.
--force replaces an existing file.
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
		in, err := parseArgs(args, 1, nil)
		if err != nil {
			return err
		}
		description, err := read(in[0], stdin)
		if err != nil {
			return err
		}
		score, err := core.Parse(description)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, score.Summary())
	case "create":
		in, out, force, err := parseOutputArgs(args, 1)
		if err != nil {
			return err
		}
		description, err := read(in[0], stdin)
		if err != nil {
			return err
		}
		if err := core.Create(description, out, force); err != nil {
			return err
		}
		fmt.Fprintln(stdout, out)
	case "render":
		in, out, force, err := parseOutputArgs(args, 1)
		if err != nil {
			return err
		}
		made, err := core.Convert(in[0], out, force)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, strings.Join(made, "\n"))
	case "read":
		return readScore(args, stdout)
	case "edit":
		in, out, force, err := parseOutputArgs(args, 2)
		if err != nil {
			return err
		}
		edit, err := read(in[1], stdin)
		if err != nil {
			return err
		}
		result, err := core.EditPart(in[0], edit, out, force)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, result.Summary())
	case "add-measures":
		return addMeasures(args, stdout)
	case "remove-measures":
		return removeMeasures(args, stdout)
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

func readScore(args []string, stdout io.Writer) error {
	var part, measures string
	var staff int
	in, err := parseArgs(args, 1, func(flags *flag.FlagSet) {
		flags.StringVar(&part, "part", "", "")
		flags.IntVar(&staff, "staff", 0, "")
		flags.StringVar(&measures, "measures", "", "")
	})
	if err != nil {
		return err
	}
	var found any
	if part == "" && staff == 0 && measures == "" {
		found, err = core.Describe(in[0])
	} else {
		var first, last int
		if first, last, err = parseRange(measures); err != nil {
			return err
		}
		found, err = core.ReadPart(in[0], part, staff, first, last)
	}
	if err != nil {
		return err
	}
	text, err := core.JSON(found)
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, text)
	return nil
}

// parseRange reads "5-8", "5" or, for everything, "".
func parseRange(text string) (first, last int, err error) {
	if text == "" {
		return 0, 0, nil
	}
	from, to, ok := strings.Cut(text, "-")
	if !ok {
		to = from
	}
	first, err = strconv.Atoi(from)
	last, err2 := strconv.Atoi(to)
	if err != nil || err2 != nil || first < 1 || last < first {
		return 0, 0, usageError{fmt.Errorf("bad measures %q (write them like 5 or 5-8)", text)}
	}
	return first, last, nil
}

// parseArgs reads a command's input paths and its flags, if it defines any.
// Flags can come before, between or after the inputs.
func parseArgs(args []string, want int, define func(*flag.FlagSet)) ([]string, error) {
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	if define != nil {
		define(flags)
	}
	var inputs []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, usageError{err}
		}
		if flags.NArg() == 0 {
			break
		}
		inputs = append(inputs, flags.Arg(0))
		args = flags.Args()[1:]
	}
	if len(inputs) != want {
		return nil, usageError{fmt.Errorf("expected %d input file(s), got %d", want, len(inputs))}
	}
	return inputs, nil
}

// parseOutputArgs is parseArgs for a command that writes a file.
func parseOutputArgs(args []string, want int, more ...func(*flag.FlagSet)) (in []string, out string, force bool, err error) {
	in, err = parseArgs(args, want, func(flags *flag.FlagSet) {
		flags.StringVar(&out, "o", "", "")
		flags.StringVar(&out, "out", "", "")
		flags.BoolVar(&force, "force", false, "")
		for _, define := range more {
			define(flags)
		}
	})
	if err == nil && out == "" {
		err = usageError{errors.New("say where to write with -o")}
	}
	return in, out, force, err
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

func addMeasures(args []string, stdout io.Writer) error {
	var after, count int
	in, out, force, err := parseOutputArgs(args, 1, func(flags *flag.FlagSet) {
		flags.IntVar(&after, "after", -1, "")
		flags.IntVar(&count, "count", 1, "")
	})
	if err != nil {
		return err
	}
	if after < 0 {
		return usageError{errors.New("say after which measure with --after (0 for the start)")}
	}
	result, err := core.AddMeasures(in[0], after, count, out, force)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, result.Summary())
	return nil
}

func removeMeasures(args []string, stdout io.Writer) error {
	var measures string
	in, out, force, err := parseOutputArgs(args, 1, func(flags *flag.FlagSet) {
		flags.StringVar(&measures, "measures", "", "")
	})
	if err != nil {
		return err
	}
	if measures == "" {
		return usageError{errors.New("say which measures with --measures, such as 5 or 5-8")}
	}
	first, last, err := parseRange(measures)
	if err != nil {
		return err
	}
	result, err := core.RemoveMeasures(in[0], first, last, out, force)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, result.Summary())
	return nil
}
