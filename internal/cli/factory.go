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

const (
	factoryShowUsage = `factory show --file <path>`
	factoryEditUsage = `factory edit --file <path> [--expect <fingerprint>] [--dry-run]   (changes as JSON on standard input)`
	factoryInitUsage = `factory init [<folder>] --repo <owner/name>... [--title <text>] [--description <text>] [--dry-run]`
)

type editedFactoryFile struct {
	File string `json:"file"`
	// Saved is true when the file was written: not for --dry-run, or when nothing changed.
	Saved bool `json:"saved"`
	*policy.ShownFactory
	Notices []policy.Problem `json:"notices"`
}

// factoryCmd is `ynf factory`: a local factory.yaml, shown, changed or created.
func (a *app) factoryCmd(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "show":
			return a.factoryShow(args[1:])
		case "edit":
			return a.factoryEdit(args[1:])
		case "init":
			return a.factoryInit(args[1:])
		}
	}
	return withCode(ExitUsage, errors.New(strings.Join([]string{factoryShowUsage, factoryEditUsage, factoryInitUsage}, "\n")))
}

func (a *app) factoryShow(args []string) error {
	flags := a.flags("factory show")
	file := flags.String("file", "", "")
	rest, err := a.parseAnywhere(flags, args)
	if err != nil {
		return err
	}
	if *file == "" || len(rest) > 0 {
		return withCode(ExitUsage, errors.New(factoryShowUsage))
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
	fmt.Fprintf(&b, "%s  %s\n", *file, s.Fingerprint)
	writeFactory(&b, s)
	return a.out(struct {
		File string `json:"file"`
		*policy.ShownFactory
	}{*file, s}, b.String())
}

func writeFactory(b *strings.Builder, s *policy.ShownFactory) {
	b.WriteByte('\n')
	v, _ := s.Effective.(map[string]any)
	for _, p := range slices.Sorted(maps.Keys(s.Sources)) {
		fmt.Fprintf(b, "  %-32s %s\n", p, jsonText(policy.At(v, p)))
	}
	writeFindings(b, s.Problems, s.NotChecked)
}

// factoryEdit is `factory edit`: changes to a local factory.yaml.
func (a *app) factoryEdit(args []string) error {
	flags := a.flags("factory edit")
	file := flags.String("file", "", "")
	expect := flags.String("expect", "", "")
	dryRun := flags.Bool("dry-run", false, "")
	rest, err := a.parseAnywhere(flags, args)
	if err != nil {
		return err
	}
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if *file == "" || len(rest) > 0 || given["expect"] && *expect == "" {
		return withCode(ExitUsage, errors.New(factoryEditUsage))
	}
	data, err := io.ReadAll(a.stdin)
	if err != nil {
		return err
	}
	changes, err := policy.ParseChanges(data)
	if err != nil {
		return editError(err)
	}
	doc, err := readInput("file", *file)
	if err != nil {
		return err
	}
	if *expect != "" && *expect != policy.Fingerprint(doc) {
		return stale(*file, doc)
	}
	edited, err := policy.EditFactory(doc, changes)
	if err != nil {
		return editError(err)
	}
	return a.saveFactory(*file, doc, edited, *dryRun)
}

// factoryInit is `factory init`: a new factory.yaml in a folder that has none of ynf's.
func (a *app) factoryInit(args []string) error {
	flags := a.flags("factory init")
	var repos []string
	flags.Func("repo", "", func(s string) error {
		repos = append(repos, s)
		return nil
	})
	title := flags.String("title", "", "")
	description := flags.String("description", "", "")
	dryRun := flags.Bool("dry-run", false, "")
	rest, err := a.parseAnywhere(flags, args)
	if err != nil {
		return err
	}
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if len(rest) > 1 || len(repos) == 0 || given["title"] && *title == "" || given["description"] && *description == "" {
		return withCode(ExitUsage, errors.New(factoryInitUsage+"\n  (at least one --repo)"))
	}
	folder := "."
	if len(rest) == 1 {
		folder = rest[0]
	}
	unwritable := func(err error) error {
		return withCode(ExitPolicy, reasonedError{reason: "unwritable", input: "file", err: err})
	}
	for _, d := range policy.FactoryDirs {
		switch _, err := os.Lstat(filepath.Join(folder, d)); {
		case err == nil:
			return withCode(ExitPolicy, reasonedError{reason: "factory_exists",
				err: fmt.Errorf("%s already has a factory folder, %s: edit its factory.yaml with factory edit", folder, d)})
		case !errors.Is(err, fs.ErrNotExist):
			return unwritable(err)
		}
	}
	edited, err := policy.NewFactory(repos, *title, *description)
	if err != nil {
		return editError(err)
	}
	dir := filepath.Join(folder, policy.FactoryDirs[0])
	file := filepath.Join(dir, policy.FactoryFile)
	if !*dryRun {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return unwritable(err)
		}
	}
	return a.saveFactory(file, nil, edited, *dryRun)
}

// saveFactory writes an edit of a factory.yaml, whose text was doc (nil when there was no file),
// and prints it.
func (a *app) saveFactory(file string, doc []byte, edited *policy.EditedFactory, dryRun bool) error {
	saved := edited.Changed && !dryRun
	if saved {
		if err := writeEdit(file, doc, edited.Doc); err != nil {
			return err
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s  %s\n", file, savedState(edited.Changed, saved, dryRun), edited.Shown.Fingerprint)
	writeFactory(&b, edited.Shown)
	writeNotices(&b, edited.Notices)
	return a.out(editedFactoryFile{File: file, Saved: saved, ShownFactory: edited.Shown, Notices: edited.Notices}, b.String())
}
