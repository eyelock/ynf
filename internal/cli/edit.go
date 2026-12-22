package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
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

const addUsage = `lanes add <name> --starter <starter>|--copy <lane>|--from <file> <lane> --file <path> [--base <path>] [--expect <fingerprint>] [--dry-run]`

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
	if *expect != "" && *expect != policy.Fingerprint(doc) {
		return stale(*file, doc)
	}
	edited, err := policy.Edit(doc, under, changes)
	if err != nil {
		var y *policy.YAMLError
		if errors.As(err, &y) {
			return notYAML("base", *base, err)
		}
		return editError(err)
	}
	return a.save(*file, *base, doc, edited, *dryRun)
}

func stale(file string, now []byte) error {
	is := "it is not there"
	if now != nil {
		is = "it is now " + policy.Fingerprint(now)
	}
	return withCode(ExitStale, reasonedError{reason: "stale_file", input: "file",
		err: fmt.Errorf("%s has changed since it was shown: %s", file, is)})
}

// save writes an edit of a lanes file, whose text was doc (nil when there was no file), and prints it.
func (a *app) save(file, base string, doc []byte, edited *policy.Edited, dryRun bool) error {
	saved := edited.Changed && !dryRun
	if saved {
		if err := writeEdit(file, doc, edited.Doc); err != nil {
			return err
		}
	}
	return a.out(editedFile{File: file, Base: base, Saved: saved, Shown: edited.Shown, Notices: edited.Notices}, editText(file, saved, dryRun, edited))
}

// writeEdit writes out over file, whose text was doc (nil when there was no file), and refuses a
// file that has changed since it was read.
func writeEdit(file string, doc, out []byte) error {
	unwritable := func(err error) error {
		return withCode(ExitPolicy, reasonedError{reason: "unwritable", input: "file", err: err})
	}
	if doc == nil {
		if err := createFile(file, out); err != nil {
			if errors.Is(err, fs.ErrExist) {
				now, _ := os.ReadFile(file)
				return stale(file, now)
			}
			return unwritable(err)
		}
		return nil
	}
	now, err := readInput("file", file)
	if err != nil {
		return err
	}
	if policy.Fingerprint(now) != policy.Fingerprint(doc) {
		return stale(file, now)
	}
	if err := replaceFile(file, out); err != nil {
		return unwritable(err)
	}
	return nil
}

// lanesAdd is `lanes add`: a new lane, switched off, from a starter or a copy.
func (a *app) lanesAdd(args []string) error {
	flags := a.flags("lanes add")
	file := flags.String("file", "", "")
	base := flags.String("base", "", "")
	expect := flags.String("expect", "", "")
	dryRun := flags.Bool("dry-run", false, "")
	starter := flags.String("starter", "", "")
	copyOf := flags.String("copy", "", "")
	from := flags.String("from", "", "")
	rest, err := a.parseAnywhere(flags, args)
	if err != nil {
		return err
	}
	given, sources := map[string]bool{}, 0
	flags.Visit(func(f *flag.Flag) {
		given[f.Name] = f.Value.String() == ""
		if f.Name == "starter" || f.Name == "copy" || f.Name == "from" {
			sources++
		}
	})
	want := 1
	if *from != "" {
		want = 2
	}
	// A flag given with no value is a mistake, not a flag left out.
	if *file == "" || sources != 1 || len(rest) != want || given["base"] || given["expect"] || given["starter"] || given["copy"] || given["from"] {
		return withCode(ExitUsage, errors.New(addUsage))
	}

	doc, err := os.ReadFile(*file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		doc = nil
	case err != nil:
		return withCode(ExitPolicy, reasonedError{reason: "unreadable", input: "file", err: err})
	case doc == nil:
		doc = []byte{}
	}
	add := policy.NewLane{Name: rest[0], Starter: *starter, Copy: *copyOf}
	var under []byte
	if *base != "" {
		if under, err = readInput("base", *base); err != nil {
			return err
		}
	}
	if *from != "" {
		if add.From, err = readInput("from", *from); err != nil {
			return err
		}
		add.Lane = rest[1]
	}
	if *expect != "" && (doc == nil || *expect != policy.Fingerprint(doc)) {
		return stale(*file, doc)
	}
	edited, err := policy.Add(doc, under, add)
	if err != nil {
		var y *policy.YAMLError
		var other *policy.SourceError
		switch {
		case errors.As(err, &y):
			return notYAML("base", *base, err)
		case errors.As(err, &other):
			if *from != "" {
				return notYAML("from", *from, err)
			}
			return notYAML("file", *file, err)
		}
		return editError(err)
	}
	return a.save(*file, *base, doc, edited, *dryRun)
}

// lanesStarters is `lanes starters`: the lanes built into ynf.
func (a *app) lanesStarters(args []string) error {
	rest, err := a.parseAnywhere(a.flags("lanes starters"), args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return withCode(ExitUsage, errors.New("lanes starters"))
	}
	var b strings.Builder
	for _, s := range policy.Starters {
		fmt.Fprintf(&b, "%-10s %s\n", s.Name, s.Description)
	}
	return a.out(map[string]any{"starters": policy.Starters}, b.String())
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
		input := ""
		if e.Reason == policy.ReasonNotYAML {
			input = "file"
		}
		return withCode(ExitPolicy, reasonedError{reason: e.Reason, input: input, problems: e.Problems, err: err})
	}
	return withCode(ExitPolicy, err)
}

// createFile writes a new file whole, and fails when there is one already.
func createFile(path string, doc []byte) error {
	tmp, err := writeBeside(path, doc, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	return os.Link(tmp, path)
}

// writeBeside writes doc to a temporary file in the folder of target, and returns its name.
func writeBeside(target string, doc []byte, mode os.FileMode) (string, error) {
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".*")
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(doc)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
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
	tmp, err := writeBeside(target, doc, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	return os.Rename(tmp, target)
}

// savedState says what became of an edit.
func savedState(changed, saved, dryRun bool) string {
	switch {
	case !changed:
		return "unchanged"
	case dryRun:
		return "not saved (--dry-run)"
	case !saved:
		return "not saved"
	}
	return "saved"
}

func writeNotices(b *strings.Builder, notices []policy.Problem) {
	if len(notices) == 0 {
		return
	}
	b.WriteString("\nnotices:\n")
	for _, n := range notices {
		fmt.Fprintf(b, "  %s\n", strings.TrimPrefix(n.Path+": "+n.Message, ": "))
	}
}

func editText(file string, saved, dryRun bool, e *policy.Edited) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s  %s\n", file, savedState(e.Changed, saved, dryRun), e.Shown.Fingerprint)
	for _, name := range slices.Sorted(maps.Keys(e.Shown.Lanes)) {
		l := e.Shown.Lanes[name]
		fmt.Fprintf(&b, "\nlane %s\n", name)
		for _, p := range slices.Sorted(maps.Keys(l.Sources)) {
			fmt.Fprintf(&b, "  %-32s %-24s %s\n", p, jsonText(policy.At(l.Effective, p)), l.Sources[p])
		}
	}
	writeFindings(&b, e.Shown.Problems, e.Shown.NotChecked)
	writeNotices(&b, e.Notices)
	return b.String()
}
