// Package cmdtracker is the command tracker provider (ADR-003): any other source, read and written
// by running a program once for each call, with JSON on stdin and stdout to the published schema
// (docs/schema/command-tracker.schema.json). No shell and no model are involved.
package cmdtracker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/eyelock/ynf"
	"github.com/eyelock/ynf/internal/facts"
	"github.com/eyelock/ynf/internal/telemetry"
	"github.com/eyelock/ynf/internal/tracker"
)

const (
	schemaURL = "https://eyelock.github.io/ynf/schema/command-tracker.schema.json"
	// maxOutput is the most a command may write on stdout for one call.
	maxOutput = 8 << 20
	// maxError is how much of the end of a failed command's stderr an error carries.
	maxError = 2000
	// waitDelay is how long ynf waits for a command's output to close after it exits or is killed.
	waitDelay = 10 * time.Second
)

// Config is a command tracker as factory.yaml declares it.
type Config struct {
	Provider string `json:"provider"`
	// Site is the tracker's web address; its host names the tracker in item keys.
	Site string `json:"site"`
	// Command is the program and its first arguments; Env names the variables it is given.
	Command []string `json:"command"`
	Env     []string `json:"env"`
	// Comment and Label are whether the command takes those writes.
	Comment bool `json:"comment"`
	Label   bool `json:"label"`
	// Done is merged (the default) or cleared; RecheckAfter and ReportsCheckedAt go with cleared.
	Done             string `json:"done"`
	RecheckAfter     string `json:"recheck_after"`
	ReportsCheckedAt bool   `json:"reports_checked_at"`
}

// Tracker is a command tracker.
type Tracker struct {
	cfg        Config
	host       string
	completion tracker.Completion
	outputs    map[string]*jsonschema.Schema
}

// Parse reads a factory.yaml tracker entry.
func Parse(m map[string]any) (Config, error) {
	var c Config
	b, err := json.Marshal(m)
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("tracker: %w", err)
	}
	return c, nil
}

// New builds the tracker.
func New(c Config) (*Tracker, error) {
	u, err := url.Parse(c.Site)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("site %q is not a web address", c.Site)
	}
	if len(c.Command) == 0 || c.Command[0] == "" {
		return nil, errors.New("command: no program named")
	}
	completion, err := tracker.ParseCompletion(c.Done, c.RecheckAfter, c.ReportsCheckedAt)
	if err != nil {
		return nil, err
	}
	outputs, err := compileOutputs()
	if err != nil {
		return nil, err
	}
	return &Tracker{cfg: c, host: u.Hostname(), completion: completion, outputs: outputs}, nil
}

// compileOutputs compiles the schema of what each operation writes.
func compileOutputs() (map[string]*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(ynf.CommandTrackerSchema))
	if err != nil {
		return nil, fmt.Errorf("schema %s: %w", schemaURL, err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(schemaURL, doc); err != nil {
		return nil, err
	}
	out := map[string]*jsonschema.Schema{}
	for op, def := range map[string]string{"search": "searchOutput", "get": "getOutput", "comment": "writeOutput", "label": "writeOutput"} {
		if out[op], err = c.Compile(schemaURL + "#/$defs/" + def); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Host is the tracker's host, as item keys name it.
func (t *Tracker) Host() string { return t.host }

// Completion implements tracker.Completing.
func (t *Tracker) Completion() tracker.Completion { return t.completion }

// Takes implements tracker.Limited.
func (t *Tracker) Takes() tracker.Takes {
	return tracker.Takes{Comments: t.cfg.Comment, Labels: t.cfg.Label}
}

// Searching implements tracker.Searcher: the command is always asked for one repository's work.
func (t *Tracker) Searching() tracker.Search {
	return tracker.Search{Can: true, Scoped: true, FullNames: true}
}

// Check confirms the command is there to run, without running it.
func (t *Tracker) Check(context.Context) error {
	if _, err := exec.LookPath(t.cfg.Command[0]); err != nil {
		return fmt.Errorf("%s: its command: %w", t.host, err)
	}
	return nil
}

// Search implements tracker.Searcher.
func (t *Tracker) Search(ctx context.Context, repo string) ([]tracker.Job, error) {
	var out struct {
		Jobs []struct {
			Key     string   `json:"key"`
			Signals []string `json:"signals"`
		} `json:"jobs"`
	}
	if err := t.run(ctx, "search", repo, map[string]any{"repo": repo}, &out); err != nil {
		return nil, err
	}
	var jobs []tracker.Job
	seen := map[string]bool{}
	for _, j := range out.Jobs {
		if !seen[j.Key] {
			seen[j.Key] = true
			jobs = append(jobs, tracker.Job{Key: j.Key, Signals: j.Signals})
		}
	}
	return jobs, nil
}

// Get implements tracker.Tracker.
func (t *Tracker) Get(ctx context.Context, key string) (facts.Ticket, tracker.Text, error) {
	var out struct {
		Ticket *struct {
			Title     string   `json:"title"`
			Body      string   `json:"body"`
			URL       string   `json:"url"`
			State     string   `json:"state"`
			Labels    []string `json:"labels"`
			Repo      string   `json:"repo"`
			CheckedAt string   `json:"checked_at"`
		} `json:"ticket"`
	}
	if err := t.run(ctx, "get", key, map[string]any{"key": key}, &out); err != nil {
		return facts.Ticket{}, tracker.Text{}, err
	}
	if out.Ticket == nil {
		return facts.Ticket{}, tracker.Text{}, fmt.Errorf("%s: %s: %w", t.host, key, tracker.ErrNotFound)
	}
	k := out.Ticket
	ft := facts.Ticket{Key: key, State: k.State, Labels: k.Labels, Repo: k.Repo}
	slices.Sort(ft.Labels)
	if k.CheckedAt != "" {
		at, err := time.Parse(time.RFC3339, k.CheckedAt)
		if err != nil {
			return ft, tracker.Text{}, fmt.Errorf("%s: get: checked_at %q is not an RFC 3339 time", t.host, k.CheckedAt)
		}
		ft.CheckedAt = &at
	}
	return ft, tracker.Text{Title: k.Title, Body: k.Body, URL: k.URL}, nil
}

// Comment implements tracker.Tracker: the command posts the text unless the marker is there.
func (t *Tracker) Comment(ctx context.Context, key, marker, body string) error {
	if !t.cfg.Comment {
		return fmt.Errorf("%s: it takes no comments", t.host)
	}
	return t.run(ctx, "comment", key, map[string]any{"key": key, "marker": marker, "text": body + "\n\n" + marker}, nil)
}

// Label implements tracker.Tracker.
func (t *Tracker) Label(ctx context.Context, key string, add, remove []string) error {
	if !t.cfg.Label {
		return fmt.Errorf("%s: it takes no labels", t.host)
	}
	// An empty list, never null.
	in := map[string]any{"key": key, "add": append([]string{}, add...), "remove": append([]string{}, remove...)}
	return t.run(ctx, "label", key, in, nil)
}

// run runs one operation and reads what it writes into out, if out is not nil. A command that
// does not exit 0, or writes what the schema does not allow, is an error.
func (t *Tracker) run(ctx context.Context, op, arg string, in map[string]any, out any) error {
	stdin, err := json.Marshal(in)
	if err != nil {
		return err
	}
	args := append(slices.Clone(t.cfg.Command[1:]), op, arg)
	// The program is the factory's own configuration, run without a shell.
	cmd := exec.CommandContext(ctx, t.cfg.Command[0], args...) //nolint:gosec
	cmd.Env = tracker.ChildEnv(t.cfg.Env)
	telemetry.Command(ctx, cmd)
	cmd.WaitDelay = waitDelay
	cmd.Stdin = bytes.NewReader(stdin)
	stdout, stderr := &head{max: maxOutput}, &tail{max: maxError}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		if said := strings.TrimSpace(string(stderr.b)); said != "" {
			return fmt.Errorf("%s: %s: %w: %s", t.host, op, err, said)
		}
		return fmt.Errorf("%s: %s: %w", t.host, op, err)
	}
	if stdout.over {
		return fmt.Errorf("%s: %s: wrote more than %d bytes", t.host, op, maxOutput)
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(stdout.b.Bytes()))
	if err != nil {
		return fmt.Errorf("%s: %s: its output is not one JSON value: %w", t.host, op, err)
	}
	if err := t.outputs[op].Validate(v); err != nil {
		return fmt.Errorf("%s: %s: its output does not match the schema: %w", t.host, op, err)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(stdout.b.Bytes(), out)
}

// head keeps the first max bytes written to it, and notes there were more.
type head struct {
	b    bytes.Buffer
	max  int
	over bool
}

func (h *head) Write(p []byte) (int, error) {
	room := h.max - h.b.Len()
	if len(p) > room {
		h.over = true
		h.b.Write(p[:room])
		return len(p), nil
	}
	return h.b.Write(p)
}

// tail keeps the last max bytes written to it.
type tail struct {
	b   []byte
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	return len(p), nil
}
