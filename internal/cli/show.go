package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/eyelock/ynf"
	"github.com/eyelock/ynf/internal/policy"
)

// features is what this ynf can do that an earlier one could not, for a client that asks before it
// calls (`ynf version --format json`). Entries are only ever added.
var features = []string{"lanes-show-file", "factory-show-file", "schema", "lanes-edit", "lanes-add",
	"lanes-vendor-defaults", "lanes-vendors", "factory-title"}

// reasonedError carries a stable reason name, and the problems behind it, beside an error.
type reasonedError struct {
	reason string
	// input is which file a command could not take, "file" or "base"; empty when not about one.
	input    string
	problems []policy.Problem
	err      error
}

func (e reasonedError) Error() string { return e.err.Error() }
func (e reasonedError) Unwrap() error { return e.err }

// errorBody is the error object for --format json: code and message, and for a refusal ynf can
// name, its reason and problems.
func errorBody(code int, err error) map[string]any {
	body := map[string]any{"code": code, "message": err.Error()}
	var r reasonedError
	var invalid *policy.InvalidError
	switch {
	case errors.As(err, &r):
		body["reason"] = r.reason
		if r.input != "" {
			body["input"] = r.input
		}
		if len(r.problems) > 0 {
			body["problems"] = r.problems
		}
	case errors.As(err, &invalid):
		body["reason"] = "invalid"
		body["problems"] = invalid.Problems
	}
	return body
}

// parseAnywhere parses flags that may come before, between or after the arguments, and takes
// --format after the command as well as before it. It returns the arguments.
func (a *app) parseAnywhere(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.StringVar(&a.format, "format", a.format, "")
	var rest []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, withCode(ExitUsage, err)
		}
		if fs.NArg() == 0 {
			return rest, nil
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// localVerbs are the lanes commands that need no configuration: those that change a local file,
// and starters.
var localVerbs = map[string]bool{"edit": true, "set": true, "unset": true, "remove": true, "add": true, "starters": true}

// readsLocalFile reports a command that reads only the files it is given, and so never the
// configuration.
func readsLocalFile(cmd string, rest []string) bool {
	switch cmd {
	case "schema":
		return true
	case "lanes", "factory":
		if cmd == "lanes" && len(rest) > 0 && localVerbs[rest[0]] {
			return true
		}
		if len(rest) == 0 || rest[0] != "show" {
			return false
		}
		return slices.ContainsFunc(rest[1:], func(s string) bool {
			name, _, _ := strings.Cut(strings.TrimLeft(s, "-"), "=")
			return strings.HasPrefix(s, "-") && name == "file"
		})
	}
	return false
}

// readInput reads a file named on the command line.
func readInput(input, path string) ([]byte, error) {
	doc, err := os.ReadFile(path)
	if err != nil {
		return nil, withCode(ExitPolicy, reasonedError{reason: "unreadable", input: input, err: err})
	}
	return doc, nil
}

func notYAML(input, path string, err error) error {
	return withCode(ExitPolicy, reasonedError{reason: "not_yaml", input: input,
		problems: []policy.Problem{{Code: policy.CodeNotYAML, Message: err.Error()}},
		err:      fmt.Errorf("%s: %w", path, err)})
}

type shownFile struct {
	File string `json:"file"`
	Base string `json:"base,omitempty"`
	*policy.Shown
}

// lanesShowFile is `lanes show --file`: a local lanes file, over another when --base is given.
func (a *app) lanesShowFile(file, base string, args []string) error {
	if len(args) > 1 {
		return withCode(ExitUsage, errors.New("lanes show --file takes at most one lane"))
	}
	doc, err := readInput("file", file)
	if err != nil {
		return err
	}
	var under []byte
	if base != "" {
		if under, err = readInput("base", base); err != nil {
			return err
		}
	}
	s, err := policy.Show(doc, under)
	if err != nil {
		var y *policy.YAMLError
		if errors.As(err, &y) && y.Base {
			return notYAML("base", base, err)
		}
		return notYAML("file", file, err)
	}
	if len(args) == 1 {
		l, ok := s.Lanes[args[0]]
		if !ok {
			return withCode(ExitPolicy, reasonedError{reason: "no_such_lane", problems: s.Problems, err: fmt.Errorf("%s has no lane %q", file, args[0])})
		}
		s.Lanes = map[string]*policy.ShownLane{args[0]: l}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s\n", file, s.Fingerprint)
	if base != "" {
		fmt.Fprintf(&b, "over %s\n", base)
	}
	for _, name := range slices.Sorted(maps.Keys(s.Lanes)) {
		l := s.Lanes[name]
		fmt.Fprintf(&b, "\nlane %s\n", name)
		if !l.InFile {
			b.WriteString("  (only in the base file)\n")
		}
		for _, p := range slices.Sorted(maps.Keys(l.Sources)) {
			fmt.Fprintf(&b, "  %-32s %-24s %s\n", p, jsonText(policy.At(l.Effective, p)), l.Sources[p])
		}
		for _, n := range l.Notes {
			fmt.Fprintf(&b, "  note: %s\n", n.Message)
		}
	}
	writeFindings(&b, s.Problems, s.NotChecked)
	return a.out(shownFile{File: file, Base: base, Shown: s}, b.String())
}

// factoryCmd is `ynf factory show --file`.
func (a *app) factoryCmd(args []string) error {
	if len(args) == 0 || args[0] != "show" {
		return withCode(ExitUsage, errors.New("factory show --file <path>"))
	}
	fs := a.flags("factory show")
	file := fs.String("file", "", "")
	rest, err := a.parseAnywhere(fs, args[1:])
	if err != nil {
		return err
	}
	if *file == "" || len(rest) > 0 {
		return withCode(ExitUsage, errors.New("factory show --file <path>"))
	}
	doc, err := readInput("file", *file)
	if err != nil {
		return err
	}
	s, err := policy.ShowFactory(doc)
	if err != nil {
		return notYAML("file", *file, err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s\n\n", *file, s.Fingerprint)
	for _, p := range slices.Sorted(maps.Keys(s.Sources)) {
		v, _ := s.Effective.(map[string]any)
		fmt.Fprintf(&b, "  %-32s %s\n", p, jsonText(policy.At(v, p)))
	}
	writeFindings(&b, s.Problems, s.NotChecked)
	return a.out(struct {
		File string `json:"file"`
		*policy.ShownFactory
	}{*file, s}, b.String())
}

// schema prints the schema this ynf checks a file against, whatever --format says: it is JSON.
func (a *app) schema(args []string) error {
	fs := a.flags("schema")
	rest, err := a.parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	schemas := map[string][]byte{"lanes": ynf.LanesSchema, "factory": ynf.FactorySchema}
	if len(rest) != 1 || schemas[rest[0]] == nil {
		return withCode(ExitUsage, errors.New("schema lanes|factory"))
	}
	_, err = a.stdout.Write(schemas[rest[0]])
	return err
}

func writeFindings(b *strings.Builder, problems, notChecked []policy.Problem) {
	for _, list := range []struct {
		title string
		all   []policy.Problem
	}{{"problems", problems}, {"not checked", notChecked}} {
		if len(list.all) == 0 {
			continue
		}
		fmt.Fprintf(b, "\n%s:\n", list.title)
		for _, p := range list.all {
			if p.Path != "" {
				fmt.Fprintf(b, "  %s: %s\n", p.Path, p.Message)
			} else {
				fmt.Fprintf(b, "  %s\n", p.Message)
			}
		}
	}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
