package cli

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/eyelock/ynf/internal/engine"
	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/lease"
	"github.com/eyelock/ynf/internal/memory"
	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/runner"
	"github.com/eyelock/ynf/internal/store"
	"github.com/eyelock/ynf/internal/telemetry"
	"github.com/eyelock/ynf/internal/tracker"
	"gopkg.in/yaml.v3"
)

type cryptoReader struct{}

func (cryptoReader) Read(p []byte) (int, error) { return rand.Read(p) }

func (a *app) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	return fs
}

// doctor reports what ynf found: config, store, token, and the providers it detects (ADR-012).
func (a *app) doctor(ctx context.Context) error {
	type check struct {
		Name   string `json:"name"`
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
	}
	var checks []check
	unreadable := map[string]bool{}
	add := func(name string, ok bool, detail string) { checks = append(checks, check{name, ok, detail}) }
	// Docker is needed only when a lane runs in it; inside the factory image every run is inline.
	// Until the lanes are read, assume it is.
	needDocker, lanesRead := false, false

	if err := a.loadConfig(); err != nil {
		add("config", false, err.Error())
	} else {
		detail := a.cfg.Path
		if len(a.cfg.Shadowed) > 0 {
			detail += " (shadows " + strings.Join(a.cfg.Shadowed, ", ") + ")"
		}
		add("config", true, detail)
		if ok, detail := a.spoolCheck(); detail != "" {
			add("telemetry", ok, detail)
		}
		if _, err := a.engine(); err != nil {
			add("engine", false, err.Error())
		} else {
			add("store", true, a.cfg.Store)
			enrolled, err := a.eng.Enrolled(ctx)
			if fp, ferr := a.eng.Factory(ctx); ferr == nil && fp != nil {
				from := ""
				if fp.Ref != "" {
					from = ", from " + fp.Ref + " and not the default branch"
				}
				add("factory", true, fmt.Sprintf("%s at %.7s%s (%s)", fp.Repo, fp.SHA, from, fp.Dir))
			}
			if err != nil {
				add("repos", false, err.Error())
			} else {
				add("repos", true, strings.Join(enrolled, ", "))
			}
			for _, r := range enrolled {
				rp, err := a.eng.Policy(ctx, r)
				if err != nil {
					add("lanes "+r, false, err.Error())
					continue
				}
				lanesRead = true
				for _, l := range rp.File.Lanes {
					if ex, err := a.eng.Executor(l.Run.Executor); l.On() && l.Kind != policy.KindNotify && (err != nil || ex.Name() == "docker") {
						needDocker = true
					}
				}
				dir := rp.Dir
				if dir == "" {
					dir = "the configuration repository's lanes only"
				}
				detail := fmt.Sprintf("%s on %s at %.7s: %s", dir, rp.Base, rp.SHA, strings.Join(rp.File.Names(), ", "))
				if len(rp.Shadowed) > 0 {
					detail += "; shadows " + strings.Join(rp.Shadowed, ", ")
				}
				add("lanes "+r, true, detail)
			}
			// Which checks gate a pull request comes from branch protection and the rulesets. When
			// neither can be read, every check gates instead; ynf still works, so it is not a failure.
			if reps, err := a.eng.RequiredChecks(ctx); err != nil {
				add("required checks", false, err.Error())
			} else {
				for _, rp := range reps {
					name := "required checks " + rp.Repo
					switch {
					case rp.Known:
						add(name, true, fmt.Sprintf("%s: %s", rp.Branch, strings.Join(rp.Checks, ", ")))
						if len(rp.Checks) == 0 && rp.Workflows != nil && *rp.Workflows == 0 {
							// Nothing will report on a pull request, so no item reaches in_review.
							add("ci "+rp.Repo, false, fmt.Sprintf("no workflow files and no required checks on %s: no CI will report on a pull request, so an item stays proposed and escalates after the lane's no_ci_after (unless an outside CI reports statuses)", rp.Branch))
							unreadable["ci "+rp.Repo] = true
						}
					default:
						add(name, false, fmt.Sprintf("not readable on %s, so every check gates a pull request: %s", rp.Branch, rp.Detail))
						unreadable[name] = true
					}
				}
			}
			if repo, problem, err := a.eng.EscalationCheck(ctx); err != nil {
				add("escalations", false, err.Error())
			} else if repo != "" {
				name := "escalations " + repo
				add(name, problem == "", cmp.Or(problem, "private, and it takes issues"))
				unreadable[name] = true // a warning, not a failure
			}
			for _, r := range enrolled {
				rp, err := a.eng.Policy(ctx, r)
				if err != nil {
					continue // its lanes line says why
				}
				notes, err := a.eng.EscalationNotes(ctx, rp.File)
				for _, n := range notes {
					name := "escalations " + r
					add(name, false, n.Message)
					unreadable[name] = true
				}
				if err != nil {
					add("escalations", false, err.Error())
				}
			}
			if conns, err := a.eng.Connections(ctx); err != nil {
				add("connections", false, err.Error())
			} else {
				for _, c := range conns {
					if c.Kind == "tracker" && c.Detail == "its forge's issues" {
						continue // the forge's own line says it
					}
					add(c.Kind+" "+c.Name, c.OK, c.Host+": "+c.Detail)
				}
			}
		}
	}
	optional := map[string]bool{"ynh": true, "ynm": true, "ynr": true, "memory queue": true} // ADR-012
	maps.Copy(optional, unreadable)
	if a.eng != nil {
		// Writes ynm could not take wait in ynf's store: worth saying, not a failure.
		if n, since, err := a.eng.MemoryQueued(ctx); err == nil && n > 0 {
			add("memory queue", false, fmt.Sprintf("%d memory writes queued since %s", n, since.Local().Format(time.RFC3339)))
		}
	}
	for _, tool := range []struct{ name, args string }{{"git", "--version"}, {"docker", "version --format {{.Server.Version}}"}, {"ynh", "version"}, {"ynm", "--version"}, {"ynr", ""}} {
		if tool.name == "ynh" {
			// The same detection a lane with no runner uses (ADR-012), so doctor and a run agree.
			d := runner.DetectedYnh(ctx)
			detail := "not found or not working (" + d.Detail + ")"
			switch {
			case d.Found:
				detail = fmt.Sprintf("%s, capabilities %s, features %s: detected, used by a lane with no runner and a ynh block", d.Version, d.Capabilities, featureList(d.Features))
			case d.Capabilities != "":
				detail = "found but not supported (" + d.Detail + ")"
			}
			add("ynh", d.Found, detail)
			continue
		}
		if tool.name == "ynr" {
			// Detected like ynh, and unlike it nothing uses it by being found (ADR-012).
			ok, detail := ynrCheck(ctx, a.cfg)
			add("ynr", ok, detail)
			continue
		}
		c := exec.CommandContext(ctx, tool.name, strings.Fields(tool.args)...)
		telemetry.Command(ctx, c)
		out, err := c.Output()
		detail := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
		if err != nil {
			detail = "not found or not working (" + err.Error() + ")"
			if tool.name == "docker" && lanesRead && !needDocker {
				detail = "not needed: no lane runs in docker here"
				optional[tool.name] = true
			}
		}
		add(tool.name, err == nil, detail)
	}
	if a.cfg != nil {
		if line, ok := a.memoryLine(); line != "" {
			add("memory", ok, line)
			optional["memory"] = true
		}
	}
	var b strings.Builder
	ok := true
	for _, c := range checks {
		mark := "ok  "
		if !c.OK {
			mark = "FAIL"
			if optional[c.Name] {
				mark = "--  "
			} else {
				ok = false
			}
		}
		fmt.Fprintf(&b, "%s  %-24s %s\n", mark, c.Name, c.Detail)
	}
	if err := a.out(map[string]any{"ok": ok, "checks": checks}, b.String()); err != nil {
		return err
	}
	if !ok {
		return withCode(ExitPolicy, errors.New("doctor found problems"))
	}
	return nil
}

// memoryLine says whether memory is on and why, for doctor: explicit settings, or detection
// (ADR-012), which needs ynm on PATH and a store.
func (a *app) memoryLine() (string, bool) {
	enabled, _, cwd := a.cfg.MemorySettings()
	transport, _, _, _ := a.cfg.MemoryTransport()
	switch {
	case enabled != nil && !*enabled:
		return "off: memory.provider is none", true
	case transport == "http":
		return "on: hosted ynm, memory.transport http", true
	case enabled != nil:
		return "on: memory.provider ynm", true
	}
	m, why := memory.Detect(cwd)
	if m == nil {
		return "off: " + why, false
	}
	return "on: " + why, true
}

func (a *app) lanesCmd(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return withCode(ExitUsage, errors.New("lanes validate|show|edit|set|unset|remove|add|starters"))
	}
	switch args[0] {
	case "edit", "set", "unset", "remove":
		return a.lanesEdit(args[0], args[1:])
	case "add":
		return a.lanesAdd(args[1:])
	case "starters":
		return a.lanesStarters(args[1:])
	case "validate":
		fs := a.flags("lanes validate")
		file := fs.String("file", ".agents/factory/lanes.yaml", "")
		repo := fs.String("repo", "", "")
		if err := fs.Parse(args[1:]); err != nil {
			return withCode(ExitUsage, err)
		}
		doc, err := os.ReadFile(*file)
		if err != nil {
			return withCode(ExitPolicy, err)
		}
		if *repo != "" {
			return a.validateMerged(ctx, *repo, *file, doc)
		}
		f, err := policy.Load(doc)
		if err != nil {
			return withCode(ExitPolicy, err)
		}
		if err := checkPinRefs(ctx, f.Pins()); err != nil {
			return err
		}
		if err := checkFolderIncludes(f); err != nil {
			return err
		}
		out := withPins(map[string]any{"valid": true, "file": *file, "lanes": f.Names()}, f.Pins())
		notes := f.Notes()
		out["notes"] = notes
		return a.out(out, fmt.Sprintf("%s: valid, %d lanes (%s)", *file, len(f.Lanes), strings.Join(f.Names(), ", "))+pinLines(f.Pins())+noteLines(notes))
	case "show":
		fs := a.flags("lanes show")
		repo := fs.String("repo", "", "")
		file := fs.String("file", "", "")
		base := fs.String("base", "", "")
		rest, err := a.parseAnywhere(fs, args[1:])
		if err != nil {
			return err
		}
		given := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
		if given["file"] || given["base"] {
			if *file == "" || given["base"] && *base == "" || given["repo"] {
				return withCode(ExitUsage, errors.New("lanes show --file <path> [--base <path>] [lane]: local files, without --repo"))
			}
			return a.lanesShowFile(*file, *base, rest)
		}
		e, err := a.engine()
		if err != nil {
			return err
		}
		if *repo == "" {
			if *repo, err = onlyRepo(ctx, e); err != nil {
				return err
			}
		}
		rp, err := e.Policy(ctx, *repo)
		if err != nil {
			return withCode(ExitPolicy, err)
		}
		lanes := rp.File.Lanes
		var name string
		if len(rest) > 0 {
			name = rest[0]
		}
		if name != "" {
			l, ok := lanes[name]
			if !ok {
				return withCode(ExitPolicy, fmt.Errorf("%s has no lane %q", *repo, name))
			}
			lanes = map[string]policy.Lane{name: l}
		}
		shown := map[string]any{"repo": rp.Repo, "dir": rp.Dir, "ref": rp.Base, "sha": rp.SHA, "lanes": lanes}
		// What a lane that names no runner resolves to on this host (ADR-012), which no lane says.
		resolves := map[string]string{}
		for name, l := range lanes {
			if l.Run.Runner != "" {
				continue
			}
			if res, err := runner.Resolve(l, e.HostYnh(ctx)); err != nil {
				resolves[name] = "none: " + err.Error()
			} else {
				resolves[name] = res.Note
			}
		}
		if len(resolves) > 0 {
			shown["resolves"] = resolves
		}
		shownFile := &policy.File{Lanes: lanes}
		withPins(shown, shownFile.Pins())
		if notes := shownFile.VendorNotes(); len(notes) > 0 {
			shown["notes"] = notes
		}
		if rp.Config != nil {
			// Which layer set each value (ADR-006): the configuration repository or the repository.
			shown["config"] = configLayer(rp.Config)
			sources := map[string]map[string]string{}
			for name := range lanes {
				src, err := policy.LaneSources(rp.Config.Lanes, rp.Own, name)
				if err != nil {
					return err
				}
				for path, layer := range src {
					if sources[name] == nil {
						sources[name] = map[string]string{}
					}
					if layer == "repo" {
						sources[name][path] = "repo@" + short(rp.SHA)
					} else {
						sources[name][path] = "config@" + short(rp.Config.SHA)
					}
				}
			}
			shown["sources"] = sources
		}
		// Text is YAML, the language lanes are written in; --format json gets the same data as JSON.
		// It goes through JSON so both show the same keys and leave out the same empty values.
		j, err := json.Marshal(shown)
		if err != nil {
			return err
		}
		var plain any
		if err := yaml.Unmarshal(j, &plain); err != nil {
			return err
		}
		var y strings.Builder
		enc := yaml.NewEncoder(&y)
		enc.SetIndent(2)
		if err := enc.Encode(plain); err != nil {
			return err
		}
		return a.out(shown, y.String())
	}
	return withCode(ExitUsage, fmt.Errorf("unknown lanes command %q", args[0]))
}

// sweep runs searches and due items: once, until settled, or forever (serve).
func (a *app) sweep(ctx context.Context, args []string, forever bool) error {
	fs := a.flags("sweep")
	until := fs.Bool("until-settled", false, "")
	timeout := fs.Duration("timeout", 20*time.Minute, "")
	interval := fs.Duration("interval", 15*time.Second, "")
	if forever {
		*interval = time.Minute
	}
	now := fs.Bool("now", false, "")
	listen := fs.String("listen", "", "")
	secretEnv := fs.String("webhook-secret-env", "YNF_WEBHOOK_SECRET", "")
	startTokenEnv := fs.String("start-token-env", "YNF_START_TOKEN", "")
	fs.Var(&a.lanes, "lane", "")
	if err := fs.Parse(args); err != nil {
		return withCode(ExitUsage, err)
	}
	e, err := a.engine()
	if err != nil {
		return err
	}
	if *listen != "" {
		if !forever {
			return withCode(ExitUsage, errors.New("--listen is for serve"))
		}
		addr, err := a.listen(ctx, e, *listen, *secretEnv, *startTokenEnv)
		if err != nil {
			return err
		}
		e.Log.Info("receiving GitHub webhooks", "addr", addr, "path", "/webhook/github")
	}
	if *now && forever {
		return withCode(ExitUsage, errors.New("--now is for sweep"))
	}
	deadline := time.Now().Add(*timeout)
	// --now is for the first pass: an --until-settled sweep then keeps to each intake's interval.
	look := ctx
	if *now {
		look = engine.LookNow(ctx)
	}
	for {
		e.ResetPolicies()
		err := e.Sweep(look)
		look = ctx
		if err != nil {
			e.Log.Error("sweep", "err", err)
		}
		for {
			n, err := e.RunDue(ctx)
			if err != nil {
				e.Log.Error("due", "err", err)
			}
			if n == 0 {
				break
			}
		}
		settled, err := e.Settled(ctx)
		if err != nil {
			return err
		}
		switch {
		case !forever && !*until:
			return a.summary(ctx)
		case !forever && settled:
			return a.summary(ctx)
		case !forever && time.Now().After(deadline):
			_ = a.summary(ctx)
			return withCode(ExitUnsettled, fmt.Errorf("not settled after %s", *timeout))
		}
		select {
		case <-ctx.Done():
			return a.summary(context.WithoutCancel(ctx))
		case <-time.After(*interval):
		}
	}
}

func (a *app) summary(ctx context.Context) error {
	items, err := a.eng.Items(ctx)
	if err != nil {
		return err
	}
	return a.out(map[string]any{"items": items}, table(items))
}

func table(items []item.Item) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ITEM\tLANE\tSTATE\tPR\tREASON")
	for _, it := range items {
		pr := ""
		if it.PR > 0 {
			pr = "#" + strconv.Itoa(it.PR)
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", it.Ref(), it.Lane, it.State, pr, it.Reason)
	}
	_ = w.Flush()
	return b.String()
}

// key accepts an item key, or a reference (ADR-002): host/owner/name#number, owner/name#number
// on the configured forge (defaultHost), or host/KEY for a ticket on another tracker.
func key(s, defaultHost string, resolve func(name, key string) (string, error)) (string, error) {
	if strings.HasPrefix(s, "item/") {
		return s, nil
	}
	ref, _, err := parseRef(s, defaultHost, resolve)
	if err != nil {
		return "", withCode(ExitUsage, err)
	}
	return item.Key(ref), nil
}

// itemKey is key for a command that acts on a stored item. A GitHub number may be an issue or an
// adopted pull request, and the forge numbers both from one sequence, so at most one is stored:
// the short form finds the pull request's item when there is no issue's.
func itemKey(ctx context.Context, st store.Store, s, defaultHost string, resolve func(name, key string) (string, error)) (string, error) {
	k, err := key(s, defaultHost, resolve)
	if err != nil {
		return "", err
	}
	base, n, ok := strings.Cut(k, "/issues/")
	if !ok || strings.Contains(n, "/") || strings.HasPrefix(s, "item/") {
		return k, nil
	}
	if _, _, err := st.Get(ctx, k); !errors.Is(err, store.ErrNotFound) {
		return k, nil
	}
	pr := base + "/pulls/" + n
	if _, _, err := st.Get(ctx, pr); err == nil {
		return pr, nil
	}
	return k, nil
}

// parseRef resolves a reference to a tracker host and the tracker's own key, and returns the
// tracker's name when the reference used one.
func parseRef(s, defaultHost string, resolve func(name, key string) (string, error)) (tracker.Ref, string, error) {
	if repoPart, num, ok := strings.Cut(s, "#"); ok {
		n, err := strconv.Atoi(num)
		parts := strings.Split(repoPart, "/")
		if err == nil && n > 0 && (len(parts) == 2 || len(parts) == 3) && !slices.Contains(parts, "") {
			host := defaultHost
			if len(parts) == 3 {
				host, parts = parts[0], parts[1:]
			}
			return tracker.Ref{Host: host, Key: forge.IssueKey(parts[0]+"/"+parts[1], n)}, "", nil
		}
	} else if host, k, ok := strings.Cut(s, "/"); ok && host != "" && k != "" && !strings.Contains(k, "/") {
		name := ""
		if !strings.Contains(host, ".") {
			// A configured tracker's name, such as jira: stored by its host.
			if resolve == nil {
				return tracker.Ref{}, "", fmt.Errorf("%q: %q is not a host or a configured tracker", s, host)
			}
			h, err := resolve(host, k)
			if err != nil {
				return tracker.Ref{}, "", fmt.Errorf("%q: %w", s, err)
			}
			name, host = host, h
		}
		return tracker.Ref{Host: host, Key: k}, name, nil
	}
	return tracker.Ref{}, "", fmt.Errorf("%q is not a reference (owner/name#number, host/owner/name#number, host/KEY) or an item key", s)
}

func (a *app) items(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return withCode(ExitUsage, errors.New("items ls|show|log|retry|release|dismiss"))
	}
	var all, undo bool
	var reason string
	switch args[0] {
	case "ls", "dismiss":
		fs := a.flags("items " + args[0])
		if args[0] == "ls" {
			fs.BoolVar(&all, "all", false, "")
		} else {
			fs.StringVar(&reason, "reason", "", "")
			fs.BoolVar(&undo, "undo", false, "")
		}
		rest, err := a.parseAnywhere(fs, args[1:])
		if err != nil {
			return err
		}
		args = append(args[:1:1], rest...)
	}
	e, err := a.engine()
	if err != nil {
		return err
	}
	if args[0] == "ls" {
		return a.list(ctx, all)
	}
	if len(args) < 2 {
		return withCode(ExitUsage, fmt.Errorf("items %s needs an item", args[0]))
	}
	if args[0] == "dismiss" {
		switch {
		case len(args) > 2:
			return withCode(ExitUsage, errors.New("items dismiss takes one item"))
		case undo && reason != "":
			return withCode(ExitUsage, errors.New("items dismiss --undo takes no --reason"))
		case !undo && strings.TrimSpace(reason) == "":
			return withCode(ExitUsage, errors.New("items dismiss needs --reason <text>"))
		}
	}
	k, err := itemKey(ctx, e.Store, args[1], e.ForgeHost, trackerNames(ctx, e))
	if err != nil {
		return err
	}
	switch args[0] {
	case "show":
		it, _, err := lease.Load(ctx, e.Store, k)
		if err != nil {
			return err
		}
		shown, err := shownItemOf(ctx, e, it)
		if err != nil {
			return err
		}
		j, _ := json.MarshalIndent(shown, "", "  ")
		return a.out(shown, string(j))
	case "log":
		log, err := e.Store.Log(ctx, k)
		if err != nil {
			return err
		}
		var b strings.Builder
		for _, en := range log {
			fmt.Fprintf(&b, "%s  %-8s %s\n", en.Time.Format(time.RFC3339), en.Kind, summarise(en))
		}
		return a.out(log, b.String())
	case "retry", "release":
		return a.human(ctx, e, k, args[0])
	case "dismiss":
		if undo {
			return a.undismiss(ctx, e, k)
		}
		return a.dismiss(ctx, e, k, reason)
	}
	return withCode(ExitUsage, fmt.Errorf("unknown items command %q", args[0]))
}

// list is `items ls`: dismissed items are left out unless all, which says why each was dismissed.
func (a *app) list(ctx context.Context, all bool) error {
	items, err := a.eng.Items(ctx)
	if err != nil {
		return err
	}
	if !all {
		items = slices.DeleteFunc(items, func(it item.Item) bool { return it.Dismissed != nil })
	}
	text := slices.Clone(items)
	for i, it := range text {
		if it.Dismissed != nil {
			text[i].Reason = "dismissed: " + it.Dismissed.Reason
		}
	}
	return a.out(map[string]any{"items": items}, table(text))
}

// dismiss closes an escalated or quarantined item that needs no one any more. It changes only the
// store, so it works when the item's lane, tracker or forge is gone.
func (a *app) dismiss(ctx context.Context, e *engine.Engine, k, reason string) error {
	it, v, err := stored(ctx, e, k)
	if err != nil {
		return err
	}
	if !it.State.Stopped() {
		return withCode(ExitUsage, fmt.Errorf("%s is %s; dismiss is only for escalated or quarantined items", k, it.State))
	}
	if it.Lease.Held(e.Now()) {
		return fmt.Errorf("%s is being worked on by %s; release it first if that is stale", k, it.Lease.Owner)
	}
	it.Dismissed = &item.Dismissal{At: e.Now(), Reason: reason, From: it.State}
	it.State, it.NextDue, it.Lease = item.Closed, nil, nil
	return a.putNoted(ctx, e, it, v, map[string]string{"by": "human", "action": "dismiss", "reason": reason}, fmt.Sprintf("%s: dismissed", k))
}

// undismiss puts a dismissed item back in the state it was dismissed from.
func (a *app) undismiss(ctx context.Context, e *engine.Engine, k string) error {
	it, v, err := stored(ctx, e, k)
	if err != nil {
		return err
	}
	if it.Dismissed == nil {
		return withCode(ExitUsage, fmt.Errorf("%s is %s and not dismissed; there is nothing to undo", k, it.State))
	}
	if it.Lease.Held(e.Now()) {
		return fmt.Errorf("%s is being worked on by %s; release it first if that is stale", k, it.Lease.Owner)
	}
	// A later round has the job's work, so two items must not be live for it.
	switch later, _, err := lease.Load(ctx, e.Store, it.NextRoundKey()); {
	case err == nil:
		return withCode(ExitUsage, fmt.Errorf("%s has a later round, %s; its dismissal stays", k, later.Key))
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	it.State, it.Dismissed, it.Lease = it.Dismissed.From, nil, nil
	if it.AwaitsPR() {
		now := e.Now()
		it.NextDue = &now
	}
	return a.putNoted(ctx, e, it, v, map[string]string{"by": "human", "action": "undo dismiss"}, fmt.Sprintf("%s: back to %s", k, it.State))
}

func stored(ctx context.Context, e *engine.Engine, k string) (item.Item, string, error) {
	var it item.Item
	doc, v, err := e.Store.Get(ctx, k)
	if err != nil {
		return it, v, err
	}
	return it, v, json.Unmarshal(doc, &it)
}

// putNoted writes an item a person changed, sets or clears its timer to match, and logs the note.
func (a *app) putNoted(ctx context.Context, e *engine.Engine, it item.Item, v string, note map[string]string, said string) error {
	b, _ := json.Marshal(it)
	if _, err := e.Store.Put(ctx, it.Key, b, v); err != nil {
		return err
	}
	var due time.Time
	if it.NextDue != nil {
		due = *it.NextDue
	}
	if err := e.Store.Schedule(ctx, it.Key, due); err != nil {
		return err
	}
	body, _ := json.Marshal(note)
	if err := e.Store.Append(ctx, it.Key, store.LogEntry{ID: e.NewID(), Time: e.Now(), Kind: "note", Body: body}); err != nil {
		return err
	}
	return a.out(it, said)
}

// human applies an operator's decision: retry puts an escalated or quarantined item back to ready;
// release clears a stuck lease. Both are recorded.
func (a *app) human(ctx context.Context, e *engine.Engine, k, what string) error {
	doc, v, err := e.Store.Get(ctx, k)
	if err != nil {
		return err
	}
	var it item.Item
	if err := json.Unmarshal(doc, &it); err != nil {
		return err
	}
	if what == "retry" {
		if it.State != item.Escalated && it.State != item.Quarantined {
			return withCode(ExitUsage, fmt.Errorf("%s is %s; retry is only for escalated or quarantined items", k, it.State))
		}
		if it.Lease.Held(e.Now()) {
			return fmt.Errorf("%s is being worked on by %s; release it first if that is stale", k, it.Lease.Owner)
		}
		it.State, it.Reason, it.Attempts, it.Counters, it.Feedback = item.Ready, "retried by a human", 0, nil, ""
		now := e.Now()
		it.NextDue = &now
	}
	if what == "release" && !it.State.Settled() {
		// The timer still stands at the dead holder's lease expiry, so clearing the lease alone
		// would restart the work no sooner than waiting. Make it due now. A settled item has no
		// work to restart, and its timer is a wake-up to look again, so it is left as it is.
		now := e.Now()
		it.NextDue = &now
	}
	it.Lease = nil
	b, _ := json.Marshal(it)
	if _, err := e.Store.Put(ctx, k, b, v); err != nil {
		return err
	}
	if it.NextDue != nil {
		if err := e.Store.Schedule(ctx, k, *it.NextDue); err != nil {
			return err
		}
	}
	note, _ := json.Marshal(map[string]string{"by": "human", "action": what})
	if err := e.Store.Append(ctx, k, store.LogEntry{ID: e.NewID(), Time: e.Now(), Kind: "note", Body: note}); err != nil {
		return err
	}
	return a.out(it, fmt.Sprintf("%s: %s", k, map[string]string{"retry": "back to ready", "release": "lease cleared"}[what]))
}

func summarise(en store.LogEntry) string {
	switch en.Kind {
	case "decision":
		var r engine.DecisionRecord
		if json.Unmarshal(en.Body, &r) == nil {
			s := fmt.Sprintf("%s -> %s: %s", r.Input.Event.Type, r.Decision.Item.State, r.Decision.Reason)
			for _, act := range r.Decision.Actions {
				s += " [" + act.Kind + "]"
			}
			return s
		}
	case "run":
		var r engine.RunRecord
		if json.Unmarshal(en.Body, &r) == nil {
			via := ""
			if r.RunnerDetected {
				via = " (detected"
				if r.RunnerVersion != "" {
					via += " " + r.RunnerVersion
				}
				if len(r.RunnerFeatures) > 0 {
					via += "; features " + strings.Join(r.RunnerFeatures, ", ")
				}
				via += ")"
			} else if len(r.RunnerFeatures) > 0 {
				via = " (" + r.RunnerVersion + "; features " + strings.Join(r.RunnerFeatures, ", ") + ")"
			}
			if r.Executor != "" {
				via += " via " + r.Executor
			}
			return fmt.Sprintf("%s %s%s: %s, %d changed (%s)", r.RunID, r.Runner, via, strings.TrimSpace(r.Outcome+" "+r.Detail), len(r.Changed), r.Duration)
		}
	case "action":
		var r engine.ActionRecord
		if json.Unmarshal(en.Body, &r) == nil {
			return fmt.Sprintf("%s ok=%v %s", r.Action, r.OK, r.Detail)
		}
	}
	return string(en.Body)
}

// withPins adds the harnesses lanes pin from a repository to out, if any do. This says what a pin
// names without installing it: `ynf harness` installs it and says what it resolves to.
func withPins(out map[string]any, pins map[string]policy.Pin) map[string]any {
	if len(pins) > 0 {
		out["pinned_harnesses"] = pins
	}
	return out
}

// pinLines says, for each lane that pins its harness, which repository and tag or commit it takes.
func pinLines(pins map[string]policy.Pin) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(pins)) {
		fmt.Fprintf(&b, "\nlane %s pins its harness from %s at %s (installed for each run on the host; `ynf harness` resolves it)", name, pins[name].CloneURL(), pins[name].Ref)
	}
	return b.String()
}

// noteLines says each note on its own line, with the path it is about.
func noteLines(notes []policy.Problem) string {
	var b strings.Builder
	for _, n := range notes {
		fmt.Fprintf(&b, "\nnote: %s: %s", n.Path, n.Message)
	}
	return b.String()
}

// validateMerged checks a repository's lanes.yaml as ynf would use it: laid over the configuration
// repository's lanes, which a layer alone may depend on, and validated as a whole.
func (a *app) validateMerged(ctx context.Context, repo, file string, doc []byte) error {
	e, err := a.engine()
	if err != nil {
		return err
	}
	rp, err := e.PolicyWithLayer(ctx, repo, doc)
	if err != nil {
		return withCode(ExitPolicy, err)
	}
	if err := checkPinRefs(ctx, rp.File.Pins()); err != nil {
		return err
	}
	names := rp.File.Names()
	out := withPins(map[string]any{"valid": true, "file": file, "repo": repo, "lanes": names}, rp.File.Pins())
	text := fmt.Sprintf("%s: valid, %d lanes (%s)", file, len(names), strings.Join(names, ", ")) + pinLines(rp.File.Pins())
	if rp.Config != nil {
		out["config"] = configLayer(rp.Config)
		text += fmt.Sprintf("\nmerged over config@%s of %s", short(rp.Config.SHA), rp.Config.Where())
	}
	if err := e.CheckTrackerIntakes(ctx, rp.File); err != nil {
		return withCode(ExitPolicy, err)
	}
	unreached, err := e.EscalationNotes(ctx, rp.File)
	if err != nil {
		return withCode(ExitPolicy, err)
	}
	notes := append(rp.File.Notes(), unreached...)
	out["notes"] = notes
	text += noteLines(notes)
	return a.out(out, text)
}

func (a *app) replay(ctx context.Context, args []string) error {
	fs := a.flags("replay")
	pol := fs.String("policy", "", "")
	if len(args) == 0 {
		return withCode(ExitUsage, errors.New("replay needs an item"))
	}
	if err := fs.Parse(args[1:]); err != nil {
		return withCode(ExitUsage, err)
	}
	e, err := a.engine()
	if err != nil {
		return err
	}
	k, err := itemKey(ctx, e.Store, args[0], e.ForgeHost, trackerNames(ctx, e))
	if err != nil {
		return err
	}
	var override *policy.File
	if *pol != "" {
		doc, err := os.ReadFile(*pol)
		if err != nil {
			return withCode(ExitPolicy, err)
		}
		if override, err = replayPolicy(ctx, e, k, doc); err != nil {
			return withCode(ExitPolicy, err)
		}
	}
	log, err := e.Store.Log(ctx, k)
	if err != nil {
		return err
	}
	rs, err := engine.Replay(log, override)
	if err != nil {
		return err
	}
	var b strings.Builder
	differ := 0
	for _, r := range rs {
		mark := "same"
		if !r.Same {
			mark, differ = "DIFF", differ+1
		}
		fmt.Fprintf(&b, "%s  %-18s recorded %-11s replayed %-11s %s\n", mark, r.Event, r.Recorded.Item.State, r.Replayed.Item.State, r.Replayed.Reason)
	}
	fmt.Fprintf(&b, "%d decisions, %d differ", len(rs), differ)
	if err := a.out(map[string]any{"decisions": rs, "differ": differ}, b.String()); err != nil {
		return err
	}
	if differ > 0 {
		return withCode(ExitDifferences, fmt.Errorf("%d decisions differ", differ))
	}
	return nil
}

// replayPolicy loads the --policy file. One that fails alone may be a repository's layer, so when
// there is a configuration repository it is laid over that for the item's repository, as ynf
// would; the file's own error is reported when the item cannot say which repository that is.
func replayPolicy(ctx context.Context, e *engine.Engine, k string, doc []byte) (*policy.File, error) {
	f, err := policy.Load(doc)
	if err == nil || e.ConfigRepo == "" {
		return f, err
	}
	stored, _, gerr := e.Store.Get(ctx, k)
	if gerr != nil {
		return nil, err
	}
	var it item.Item
	if json.Unmarshal(stored, &it) != nil {
		return nil, err
	}
	rp, merr := e.PolicyWithLayer(ctx, e.ItemRepo(it), doc)
	if merr != nil {
		return nil, merr
	}
	return rp.File, nil
}

// configLayer says where the configuration repository's lanes came from; path only when the
// factory is not at the repository's root, and ref only when it is not from the default branch.
func configLayer(fp *engine.FactoryPolicy) map[string]string {
	m := map[string]string{"repo": fp.Repo, "sha": fp.SHA}
	if fp.Path != "" {
		m["path"] = fp.Path
	}
	if fp.Ref != "" {
		m["ref"] = fp.Ref
	}
	return m
}

// onlyRepo is the enrolled repository when there is exactly one, so commands can default to it.
func onlyRepo(ctx context.Context, e *engine.Engine) (string, error) {
	enrolled, err := e.Enrolled(ctx)
	if err != nil {
		return "", err
	}
	if len(enrolled) == 1 {
		return enrolled[0], nil
	}
	return "", nil
}

func short(sha string) string { return sha[:min(7, len(sha))] }

// trackerNames resolves a configured tracker's name to its host, for references.
func trackerNames(ctx context.Context, e *engine.Engine) func(name, key string) (string, error) {
	return func(name, key string) (string, error) { return e.TrackerHost(ctx, name, key) }
}

// featureList says the features a ynh listed, or "none" for one that listed no features.
func featureList(f []string) string {
	if len(f) == 0 {
		return "none"
	}
	return strings.Join(f, ", ")
}
