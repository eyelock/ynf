package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/eyelock/ynf/internal/policy"
)

const editUsage = `lanes edit --file <path> [--base <path>] [--expect <fingerprint>] [--dry-run]   (changes as JSON on standard input)
lanes set <lane>|--defaults <key>=<value>... --file <path>
lanes unset <lane>|--defaults <key>... --file <path>
lanes remove <lane> --file <path>`

type editedFile struct {
	File string `json:"file"`
	Base string `json:"base,omitempty"`
	// Saved is true when the file was written: not for --dry-run, or when nothing changed.
	Saved bool `json:"saved"`
	*policy.Shown
	Notices []policy.Problem `json:"notices"`
}

// lanesEdit is `lanes edit`, `set`, `unset` and `remove`: changes to a local lanes file.
func (a *app) lanesEdit(verb string, args []string) error {
	fs := a.flags("lanes " + verb)
	file := fs.String("file", "", "")
	base := fs.String("base", "", "")
	expect := fs.String("expect", "", "")
	dryRun := fs.Bool("dry-run", false, "")
	defaults := false
	if verb == "set" || verb == "unset" {
		fs.BoolVar(&defaults, "defaults", false, "")
	}
	rest, err := a.parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	usage := withCode(ExitUsage, errors.New(editUsage))
	if *file == "" || given["base"] && *base == "" || given["expect"] && *expect == "" {
		return usage
	}
	changes, err := a.changes(verb, defaults, rest)
	if err != nil {
		if errors.Is(err, errEditUsage) {
			return usage
		}
		return editError(err)
	}

	doc, err := readInput("file", *file)
	if err != nil {
		return err
	}
	var under []byte
	if *base != "" {
		if under, err = readInput("base", *base); err != nil {
			return err
		}
	}
	stale := func(now []byte) error {
		return withCode(ExitStale, reasonedError{reason: "stale_file", input: "file",
			err: fmt.Errorf("%s has changed since it was shown: it is now %s", *file, policy.Fingerprint(now))})
	}
	if *expect != "" && *expect != policy.Fingerprint(doc) {
		return stale(doc)
	}
	edited, err := policy.Edit(doc, under, changes)
	if err != nil {
		var y *policy.YAMLError
		if errors.As(err, &y) {
			return notYAML("base", *base, err)
		}
		return editError(err)
	}
	saved := false
	if edited.Changed && !*dryRun {
		now, err := readInput("file", *file)
		if err != nil {
			return err
		}
		if policy.Fingerprint(now) != policy.Fingerprint(doc) {
			return stale(now)
		}
		if err := replaceFile(*file, edited.Doc); err != nil {
			return withCode(ExitPolicy, reasonedError{reason: "unwritable", input: "file", err: err})
		}
		saved = true
	}
	return a.out(editedFile{File: *file, Base: *base, Saved: saved, Shown: edited.Shown, Notices: edited.Notices}, editText(*file, saved, *dryRun, edited))
}

var errEditUsage = errors.New("usage")

// changes reads what a command is asked to change.
func (a *app) changes(verb string, defaults bool, args []string) ([]policy.Change, error) {
	if verb == "edit" {
		if len(args) > 0 {
			return nil, errEditUsage
		}
		data, err := io.ReadAll(a.stdin)
		if err != nil {
			return nil, err
		}
		return policy.ParseChanges(data)
	}
	root := []string{"defaults"}
	if !defaults {
		if len(args) == 0 {
			return nil, errEditUsage
		}
		root, args = []string{"lanes", args[0]}, args[1:]
	}
	if verb == "remove" {
		if len(args) > 0 {
			return nil, errEditUsage
		}
		return []policy.Change{{Op: policy.OpUnset, Path: policy.Pointer(root...)}}, nil
	}
	if len(args) == 0 {
		return nil, errEditUsage
	}
	var out []policy.Change
	for _, arg := range args {
		c := policy.Change{Op: policy.OpUnset}
		key := arg
		if verb == "set" {
			k, v, ok := strings.Cut(arg, "=")
			if !ok {
				return nil, errEditUsage
			}
			value, err := policy.ParseValue(v)
			if err != nil {
				return nil, err
			}
			c.Op, c.Value, key = policy.OpSet, value, k
		}
		path, err := policy.DottedPath(root, key)
		if err != nil {
			return nil, err
		}
		c.Path = path
		out = append(out, c)
	}
	return out, nil
}

func editError(err error) error {
	var e *policy.EditError
	if errors.As(err, &e) {
		return withCode(ExitPolicy, reasonedError{reason: e.Reason, problems: e.Problems, err: err})
	}
	return withCode(ExitPolicy, err)
}

// replaceFile writes doc beside the file and renames it into place, keeping the file's mode and
// following a symlink, so that the file is never half written.
func replaceFile(path string, doc []byte) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(doc)
	if err == nil {
		err = tmp.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}

func editText(file string, saved, dryRun bool, e *policy.Edited) string {
	var b strings.Builder
	state := "saved"
	switch {
	case !e.Changed:
		state = "unchanged"
	case dryRun:
		state = "not saved (--dry-run)"
	case !saved:
		state = "not saved"
	}
	fmt.Fprintf(&b, "%s  %s  %s\n", file, state, e.Shown.Fingerprint)
	for _, name := range slices.Sorted(maps.Keys(e.Shown.Lanes)) {
		l := e.Shown.Lanes[name]
		fmt.Fprintf(&b, "\nlane %s\n", name)
		for _, p := range slices.Sorted(maps.Keys(l.Sources)) {
			fmt.Fprintf(&b, "  %-32s %-24s %s\n", p, jsonText(policy.At(l.Effective, p)), l.Sources[p])
		}
	}
	writeFindings(&b, e.Shown.Problems, e.Shown.NotChecked)
	if len(e.Notices) > 0 {
		b.WriteString("\nnotices:\n")
		for _, n := range e.Notices {
			fmt.Fprintf(&b, "  %s\n", strings.TrimPrefix(n.Path+": "+n.Message, ": "))
		}
	}
	return b.String()
}
