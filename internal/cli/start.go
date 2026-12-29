package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/eyelock/ynf/internal/engine"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/tracker"
)

// start is an instruction (ADR-003, ADR-011): take on one item now. Run from a terminal it is
// attended, so the uncontained process executor is allowed and --auto-approve may switch off the
// agent's approval prompts on this machine; --detach only records it for a running ynf serve.
func (a *app) start(ctx context.Context, args []string) error {
	var refArg string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		refArg, args = args[0], args[1:]
	}
	fs := a.flags("start")
	prompt := fs.String("prompt", "", "")
	var labels multi
	fs.Var(&labels, "label", "")
	repo := fs.String("repo", "", "")
	lane := fs.String("lane", "", "")
	approve := fs.String("auto-approve", "", "")
	detach := fs.Bool("detach", false, "")
	var over item.Override
	fs.StringVar(&over.Vendor, "vendor", "", "")
	fs.StringVar(&over.Vendor, "v", "", "")
	fs.StringVar(&over.Model, "model", "", "")
	fs.StringVar(&over.Effort, "effort", "", "")
	noOverride := fs.Bool("no-override", false, "")
	if err := fs.Parse(args); err != nil {
		return withCode(ExitUsage, err)
	}
	if refArg == "" && fs.NArg() == 1 {
		refArg = fs.Arg(0)
	} else if fs.NArg() > 0 {
		return withCode(ExitUsage, fmt.Errorf("start takes one reference, not %v", fs.Args()))
	}
	if (refArg == "") == (*prompt == "") {
		return withCode(ExitUsage, errors.New("start needs a reference or --prompt <text>, not both"))
	}
	if err := checkAutoApprove(*approve); err != nil {
		return err
	}
	if *approve != "" && *detach {
		return withCode(ExitUsage, errors.New("--auto-approve is for work run here, not --detach"))
	}
	if attended(*detach, a.stdin) {
		a.interactive = true // a person at a terminal started it (ADR-007); a script says --interactive
	}
	e, err := a.engine()
	if err != nil {
		return err
	}
	e.HostAutoApprove = *approve
	req := engine.StartRequest{Prompt: *prompt, Labels: labels, Lane: *lane, Detach: *detach, Override: over, NoOverride: *noOverride}
	if req.Repo, err = forgeRepo(*repo, e.ForgeHost); err != nil {
		return withCode(ExitStartRefused, err)
	}
	if refArg != "" {
		if req.Ref, req.Tracker, err = parseRef(refArg, e.ForgeHost, trackerNames(ctx, e)); err != nil {
			return withCode(ExitUsage, err)
		}
	}
	it, err := e.Start(ctx, req)
	var refused *engine.RefusedError
	if errors.As(err, &refused) {
		if refused.Code != "" {
			err = reasonedError{reason: refused.Code, err: err}
		}
		return withCode(ExitStartRefused, err)
	}
	if err != nil {
		return err
	}
	shown, err := shownItemOf(ctx, e, it)
	if err != nil {
		return err
	}
	return a.out(shown, startSummary(shown, *detach))
}

// shownItem is an item as start and items show print it: its document, and its override.
type shownItem struct {
	item.Item
	Override *item.Override `json:"override,omitempty"`
}

func shownItemOf(ctx context.Context, e *engine.Engine, it item.Item) (shownItem, error) {
	o, err := e.Override(ctx, it.Key)
	if err != nil || o.Empty() {
		return shownItem{Item: it}, err
	}
	return shownItem{Item: it, Override: &o}, nil
}

// attended reports whether a person started this run: not detached, and the input is a terminal.
// A script or CI job has none, so it gets the uncontained process executor only by saying
// --interactive.
func attended(detach bool, stdin io.Reader) bool { return !detach && isTerminal(stdin) }

// checkAutoApprove validates --auto-approve, for the commands that run work attended.
func checkAutoApprove(level string) error {
	switch level {
	case "", "edits", "all":
		return nil
	}
	return withCode(ExitUsage, fmt.Errorf("--auto-approve %q: want edits or all", level))
}

// forgeRepo reads --repo: owner/name on the configured forge, or host/owner/name naming it.
func forgeRepo(s, host string) (string, error) {
	switch parts := strings.Split(s, "/"); {
	case s == "":
		return "", nil
	case len(parts) == 2 && parts[0] != "" && parts[1] != "":
		return s, nil
	case len(parts) == 3 && parts[1] != "" && parts[2] != "":
		if parts[0] != host {
			return "", fmt.Errorf("--repo %s is on %s; this ynf works with the forge at %s", s, parts[0], host)
		}
		return parts[1] + "/" + parts[2], nil
	}
	return "", fmt.Errorf("--repo %q is not owner/name or host/owner/name", s)
}

func startSummary(it shownItem, detached bool) string {
	override := ""
	if o := it.Override; o != nil {
		for _, v := range []struct{ name, value string }{{"vendor", o.Vendor}, {"model", o.Model}, {"effort", o.Effort}} {
			if v.value != "" {
				override += " " + v.name + " " + v.value
			}
		}
		override = "\noverride:" + override
	}
	if detached {
		return fmt.Sprintf("%s: recorded in lane %s (%s); a running ynf serve takes it on%s", it.Ref(), it.Lane, it.Key, override)
	}
	s := fmt.Sprintf("%s: %s in lane %s", it.Ref(), it.State, it.Lane)
	if it.Reason != "" {
		s += " (" + it.Reason + ")"
	}
	if it.PR > 0 {
		s += fmt.Sprintf("\npull request: https://%s/%s/pull/%d", it.Forge, it.Repo, it.PR)
	}
	return s + override
}

// startBody is POST /start's request: the same instruction as the command.
type startBody struct {
	Ref    string   `json:"ref"`
	Prompt string   `json:"prompt"`
	Labels []string `json:"labels"`
	Repo   string   `json:"repo"`
	Lane   string   `json:"lane"`
	// As the command's flags of the same names.
	Vendor     string `json:"vendor"`
	Model      string `json:"model"`
	Effort     string `json:"effort"`
	NoOverride bool   `json:"no_override"`
}

// startRequest turns POST /start's body into an instruction, always detached: the worker's loop
// steps it, and the caller gets the item at once.
func startRequest(e *engine.Engine, body []byte) (engine.StartRequest, error) {
	var b startBody
	if err := json.Unmarshal(body, &b); err != nil {
		return engine.StartRequest{}, fmt.Errorf("start: %w", err)
	}
	req := engine.StartRequest{Prompt: b.Prompt, Labels: b.Labels, Lane: b.Lane, Detach: true,
		Override: item.Override{Vendor: b.Vendor, Model: b.Model, Effort: b.Effort}, NoOverride: b.NoOverride}
	var err error
	if req.Repo, err = forgeRepo(b.Repo, e.ForgeHost); err != nil {
		return req, err
	}
	if b.Ref != "" {
		var ref tracker.Ref
		if ref, req.Tracker, err = parseRef(b.Ref, e.ForgeHost, trackerNames(context.Background(), e)); err != nil {
			return req, err
		}
		req.Ref = ref
	}
	return req, nil
}
