// Package cli is the ynf command line (ADR-011). Every command takes --format json and returns one
// object; exit codes follow ADR-011.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/eyelock/ynf"
	"github.com/eyelock/ynf/internal/config"
	"github.com/eyelock/ynf/internal/decide"
	"github.com/eyelock/ynf/internal/engine"
	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/runner"
	"github.com/eyelock/ynf/internal/spool"
	"github.com/eyelock/ynf/internal/store"
	"github.com/eyelock/ynf/internal/store/s3store"
	"github.com/eyelock/ynf/internal/store/sqlite"
	"github.com/eyelock/ynf/internal/telemetry"
	"github.com/eyelock/ynf/internal/tracker"
	"github.com/eyelock/ynf/internal/tracker/cmdtracker"
	"github.com/eyelock/ynf/internal/tracker/mcptracker"
	"github.com/eyelock/ynf/internal/workspace"
	"github.com/oklog/ulid/v2"
)

// Exit codes (ADR-011).
const (
	ExitOK           = 0
	ExitUsage        = 2
	ExitAdapter      = 20 // the forge, git, docker or the store failed
	ExitPolicy       = 30 // config or lanes invalid
	ExitUnsettled    = 31 // sweep --until-settled timed out
	ExitDifferences  = 32 // replay found decisions that differ
	ExitStartRefused = 33 // start refused the item before creating anything
	ExitStale        = 34 // the file changed since it was shown (--expect)
)

const usage = `ynf: the outer loop around agent runs

Usage:
  ynf version
  ynf doctor
  ynf lanes validate [--file lanes.yaml] [--repo owner/name]
  ynf lanes show --repo owner/name [lane]
  ynf lanes show --file <path> [--base <path>] [lane]    (local files only: no config, no network)
  ynf lanes edit --file <path> [--base <path>] [--expect <fingerprint>] [--dry-run]   (changes as JSON on standard input)
  ynf lanes set|unset <lane>|--defaults <key>[=<value>]... --file <path>    lanes remove <lane> --file <path>
  ynf lanes add <name> --starter <starter>|--copy <lane>|--from <file> <lane> --file <path> [--base <path>] [--expect <fingerprint>] [--dry-run]
  ynf lanes starters            the lanes built in, for lanes add --starter
  ynf factory show --file <path>
  ynf factory edit --file <path> [--expect <fingerprint>] [--dry-run]   (changes as JSON on standard input)
  ynf factory init [<folder>] --repo <owner/name>... [--title <text>] [--description <text>] [--dry-run]
  ynf schema lanes|factory      the JSON schema this ynf checks those files against
  ynf sweep [--now] [--until-settled] [--timeout 20m] [--interval 15s] [--lane name]...
  ynf serve [--interval 1m] [--listen :8080 [--webhook-secret-env YNF_WEBHOOK_SECRET] [--start-token-env YNF_START_TOKEN]] [--lane name]...
  ynf start <ref> [--repo host/owner/name] [--lane name] [--auto-approve edits|all] [--detach] [override]
  ynf start --prompt <text> [--label prefix:value]... --repo owner/name [--lane name] [--auto-approve edits|all] [--detach] [override]
        override: [--vendor|-v name] [--model name] [--effort low|medium|high] | [--no-override]
  ynf handle --github-event <file> --github-event-name <name> [--lane name]...    (CI: GITHUB_EVENT_PATH, GITHUB_EVENT_NAME)
  ynf items ls [--all]                                                   (--all lists dismissed items too)
  ynf items show|log|retry|release <owner/name#number | key>
  ynf items dismiss <owner/name#number | key> --reason <text> | --undo
  ynf replay <owner/name#number | key> [--policy lanes.yaml]
  ynf pause|resume <lane> --reason <text> [--repo owner/name]
  ynf stats [--lane name]...
  ynf shadow run <lane> [--repo owner/name]... [--since 90d] [--limit 20] [--ticket <ref>]... [--auto-approve edits|all]
  ynf shadow ls
  ynf shadow grade [<shadow run id>] [--attempt <id> --a <grade> --b <grade>] [--regrade]
  ynf shadow report [<shadow run id> | --lane name]
  ynf forges                    the forges ynf works with, each checked
  ynf trackers                  the trackers ynf works with, each checked
  ynf ticket <ref>              read a ticket as start would, without starting it
  ynf harness [repo]...         how each lane runs, and the harness it is held to
  ynf telemetry registry [--format json]   the names ynf emits in OpenTelemetry (ynr ADR-007)
  ynf egress-proxy --allow host,*.domain [--listen :3128] [--log file]   (run inside a container)

Global flags (before the command):
  --config <path>   config file (default: config.yaml in ~/.agents/factory/ or a fallback)
  --format text|json
  --interactive     allow the uncontained process executor (ADR-007)
  --log-file <path> also write the log to this file (YNF_LOG_FILE)
  --log-format text|json   (YNF_LOG_FORMAT)
  -v                debug logging
  --version         the same as the version command
`

type app struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	cfgPath        string
	format         string
	interactive    bool
	verbose        bool
	logFile        string
	logFormat      string
	lanes          multi
	logClose       func()
	tel            *telemetry.T

	cfg *config.Config
	eng *engine.Engine

	// The spool and the collector (ADR-009, ADR-011): job is set for a factory job.
	job       bool
	tsettings config.TelemetrySettings
	spool     *spool.Spool
	spoolErr  error
	serve     *spool.Serve
	capture   string // the job's capture folder for spool files, once named
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// Run runs the command line and returns the exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return RunIn(ctx, args, os.Stdin, stdout, stderr)
}

// RunIn is Run with the input a command may read, such as the grades a person types.
func RunIn(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	a := &app{stdin: stdin, stdout: stdout, stderr: stderr}
	fs := flag.NewFlagSet("ynf", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { _, _ = fmt.Fprint(stderr, usage) }
	fs.StringVar(&a.cfgPath, "config", os.Getenv("YNF_CONFIG"), "")
	fs.StringVar(&a.format, "format", envOr("YNF_FORMAT", "text"), "")
	fs.BoolVar(&a.interactive, "interactive", false, "")
	fs.BoolVar(&a.verbose, "v", false, "")
	showVersion := fs.Bool("version", false, "")
	fs.StringVar(&a.logFile, "log-file", os.Getenv("YNF_LOG_FILE"), "")
	fs.StringVar(&a.logFormat, "log-format", envOr("YNF_LOG_FORMAT", "text"), "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	rest := fs.Args()
	if *showVersion && len(rest) == 0 {
		rest = []string{"version"} // ynf --version is ynf version
	}
	if len(rest) == 0 {
		fs.Usage()
		return ExitUsage
	}
	cmd, rest := rest[0], rest[1:]
	var err error
	switch cmd {
	case "version", "help", "-h", "--help", "telemetry", "egress-proxy":
		// These do no work to trace, and egress-proxy runs in a container of a run's.
	default:
		// Telemetry is set up once, here, before anything that logs or spawns (ADR-011). It never
		// changes output or exit codes: a serve looks for a spool again once a minute.
		a.tel = telemetry.Setup(ctx, telemetry.Options{Version: ynf.Version, Watch: cmd == "serve", Spool: a.telemetrySettings(cmd, rest)})
		ctx = a.tel.Context(ctx)
	}
	switch cmd {
	case "version":
		if _, err = a.parseAnywhere(a.flags("version"), rest); err != nil {
			break
		}
		err = a.out(struct {
			Version  string   `json:"version"`
			Features []string `json:"features"`
		}{ynf.Version, features}, "ynf "+ynf.Version)
	case "doctor":
		err = a.doctor(ctx)
	case "lanes":
		err = a.lanesCmd(ctx, rest)
	case "factory":
		err = a.factoryCmd(rest)
	case "schema":
		err = a.schema(rest)
	case "sweep":
		err = a.sweep(ctx, rest, false)
	case "serve":
		err = a.sweep(ctx, rest, true)
	case "items":
		err = a.items(ctx, rest)
	case "replay":
		err = a.replay(ctx, rest)
	case "start":
		err = a.start(ctx, rest)
	case "handle":
		err = a.handle(ctx, rest)
	case "pause", "resume":
		err = a.pause(ctx, cmd, rest)
	case "shadow":
		err = a.shadowCmd(ctx, rest)
	case "stats":
		err = a.stats(ctx, rest)
	case "forges":
		err = a.connections(ctx, "forge", rest)
	case "trackers":
		err = a.connections(ctx, "tracker", rest)
	case "ticket":
		err = a.ticket(ctx, rest)
	case "harness":
		err = a.harness(ctx, rest)
	case "telemetry":
		err = a.telemetryCmd(rest)
	case "egress-proxy":
		err = a.egressProxy(ctx, rest)
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		return ExitOK
	default:
		_, _ = fmt.Fprintf(stderr, "ynf: unknown command %q\n\n%s", cmd, usage)
		return ExitUsage
	}
	if a.eng != nil {
		a.eng.CloseTrackers()
		_ = a.eng.Store.Close()
	}
	// The flush is bounded and swallows its errors, so it never changes the exit code. It comes
	// first, so ynf's own files are closed when ynr serve is given its archive time.
	a.tel.Shutdown(context.Background())
	a.endJob()
	if a.logClose != nil {
		a.logClose()
	}
	return a.exit(err)
}

// codedError carries an exit code.
type codedError struct {
	code int
	err  error
}

func (e codedError) Error() string { return e.err.Error() }
func (e codedError) Unwrap() error { return e.err }

func withCode(code int, err error) error {
	if err == nil {
		return nil
	}
	return codedError{code, err}
}

func (a *app) exit(err error) int {
	if err == nil {
		return ExitOK
	}
	code := ExitAdapter
	var ce codedError
	if errors.As(err, &ce) {
		code = ce.code
	}
	if a.format == "json" {
		_ = json.NewEncoder(a.stdout).Encode(map[string]any{"error": errorBody(code, err)})
	} else {
		_, _ = fmt.Fprintln(a.stderr, "ynf:", err)
	}
	return code
}

// out prints v as JSON, or text as text.
func (a *app) out(v any, text string) error {
	if a.format == "json" {
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	_, err := fmt.Fprintln(a.stdout, strings.TrimRight(text, "\n"))
	return err
}

func (a *app) loadConfig() error {
	if a.cfg != nil {
		return nil
	}
	path := a.cfgPath
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		p, shadowed, err := config.Find(home)
		if err != nil {
			return withCode(ExitPolicy, err)
		}
		for _, s := range shadowed {
			_, _ = fmt.Fprintf(a.stderr, "ynf: warning: %s is shadowed by %s\n", s, p)
		}
		path = p
	}
	c, err := config.Load(path)
	if err != nil {
		return withCode(ExitPolicy, err)
	}
	if a.cfgPath == "" {
		home, _ := os.UserHomeDir()
		_, c.Shadowed, _ = config.Find(home)
	}
	a.cfg = c
	return nil
}

// logger writes structured logs to stderr as they happen and, with --log-file, to that file too:
// text (logfmt) for people, json (one object per line) for tools.
func (a *app) logger() (*slog.Logger, error) {
	level := slog.LevelInfo
	if a.verbose {
		level = slog.LevelDebug
	}
	w := a.stderr
	if a.logFile != "" {
		f, err := os.OpenFile(a.logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return nil, fmt.Errorf("--log-file: %w", err)
		}
		a.logClose = func() { _ = f.Close() }
		w = io.MultiWriter(a.stderr, f)
	}
	opts := &slog.HandlerOptions{Level: level}
	// What people read is the same with telemetry on or off: the OpenTelemetry bridge gets a copy
	// of each record after the handler has written it.
	switch a.logFormat {
	case "text":
		return slog.New(telemetry.Tee(slog.NewTextHandler(w, opts), a.tel)), nil
	case "json":
		return slog.New(telemetry.Tee(slog.NewJSONHandler(w, opts), a.tel)), nil
	}
	return nil, fmt.Errorf("--log-format %q: want text or json", a.logFormat)
}

// openStore opens the configured store (ADR-004).
func openStore(ctx context.Context, c *config.Config) (store.Store, error) {
	switch c.StoreKind() {
	case "sqlite":
		db, err := c.SQLitePath()
		if err != nil {
			return nil, withCode(ExitPolicy, err)
		}
		return sqlite.Open(db)
	case "s3":
		return s3store.Open(ctx, c.Store)
	}
	return nil, withCode(ExitPolicy, fmt.Errorf("store %s: dynamodb:// is not built yet", c.Store))
}

// engine builds the engine from config.
func (a *app) engine() (*engine.Engine, error) {
	if a.eng != nil {
		return a.eng, nil
	}
	if err := a.loadConfig(); err != nil {
		return nil, err
	}
	c := a.cfg
	ttl, hb, ci, review, err := c.Durations()
	if err != nil {
		return nil, withCode(ExitPolicy, err)
	}
	st, err := openStore(context.Background(), c)
	if err != nil {
		return nil, err
	}
	token, err := c.Token()
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	fg, err := forge.NewGitHub(token, os.Getenv("YNF_GITHUB_API"))
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	name, email := c.Author()
	logger, err := a.logger()
	if err != nil {
		_ = st.Close()
		return nil, withCode(ExitUsage, err)
	}
	fg.Log = logger
	var mu sync.Mutex
	entropy := ulid.Monotonic(cryptoReader{}, 0)
	mem, ns, level, err := memoryFor(c)
	if err != nil {
		_ = st.Close()
		return nil, withCode(ExitPolicy, err)
	}
	a.eng = &engine.Engine{
		Memory:          mem,
		MemoryNamespace: ns,
		MemoryLevel:     level,
		Store:           st, Forge: fg, ForgeHost: fg.Host(),
		Trackers:          map[string]tracker.Tracker{fg.Host(): forge.IssueTracker(fg)},
		Git:               forgeWorkspace(c.WorkPath(), token, workspace.Author{Name: name, Email: email}, fg.GitHost()),
		NewForge:          newForge(c.WorkPath(), workspace.Author{Name: name, Email: email}, githubAPI),
		NewTracker:        newTracker,
		Executor:          a.executor,
		BuildImage:        imageBuilder(c.Images.Build == nil || *c.Images.Build),
		ImageHarness:      imageHarness,
		InstallHarness:    runner.InstallHarness,
		ImageCapabilities: imageCapabilities,
		HostCapabilities:  hostCapabilities,
		DetectYnh:         runner.DetectedYnh,
		Repos:             c.Repos,
		ConfigRepo:        configRepo(c),
		ConfigPath:        configPath(c),
		ConfigRef:         configRef(c),
		Lanes:             a.lanes,
		WorkDir:           c.WorkPath(),
		Owner:             c.Owner,
		LeaseTTL:          ttl,
		Heartbeat:         hb,
		Poll:              decide.Poll{CI: ci, Review: review},
		RunTimeout:        time.Hour,
		Interactive:       a.interactive,
		Now:               func() time.Time { return time.Now().UTC() },
		NewID: func() string {
			mu.Lock()
			defer mu.Unlock()
			return ulid.MustNew(ulid.Now(), entropy).String()
		},
		Log:       logger,
		Telemetry: a.tel,
	}
	a.startJob(logger)
	return a.eng, nil
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// configRepo is the configuration repository the config names, as owner/name on the forge.
func configRepo(c *config.Config) string {
	if c.Factory == nil {
		return ""
	}
	if parts := strings.Split(c.Factory.Repo, "/"); len(parts) == 3 {
		return parts[1] + "/" + parts[2]
	}
	return c.Factory.Repo
}

// configPath is the folder in the configuration repository that holds the factory; empty is its
// root.
func configPath(c *config.Config) string {
	if c.Factory == nil {
		return ""
	}
	return c.Factory.Path
}

// configRef is the branch, tag or commit the factory is read at; empty is the default branch.
func configRef(c *config.Config) string {
	if c.Factory == nil {
		return ""
	}
	return c.Factory.Ref
}

// forgeWorkspace is the git workspace for the forge at host: it clones and pushes to that host,
// and sends the token only there. github.com keeps the workspace's defaults.
func forgeWorkspace(root, token string, author workspace.Author, host string) workspace.Workspace {
	ws := workspace.Workspace{Root: root, Token: token, Author: author}
	if host != "github.com" {
		ws.Host = host
		ws.RemoteURL = func(repo string) string {
			return "https://" + host + "/" + strings.TrimPrefix(repo, host+"/") + ".git"
		}
	}
	return ws
}

// githubAPI is a GitHub instance's API: api.github.com for the public service, /api/v3 on an
// Enterprise Server.
func githubAPI(host string) string {
	if host == "github.com" {
		return ""
	}
	return "https://" + host + "/api/v3/"
}

// newForge builds the forge instances a configuration repository declares (ADR-003): a client,
// a git workspace that clones and pushes with the forge's own token, and the tracker for its
// issues.
func newForge(root string, author workspace.Author, api func(host string) string) func(string, map[string]any) (engine.ForgeInstance, error) {
	return func(name string, cfg map[string]any) (engine.ForgeInstance, error) {
		raw, _ := cfg["url"].(string)
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return engine.ForgeInstance{}, fmt.Errorf("url %q is not a web address", raw)
		}
		host := u.Hostname()
		env, _ := cfg["token_env"].(string)
		token := os.Getenv(env)
		if token == "" {
			return engine.ForgeInstance{}, fmt.Errorf("its token is not set: %s is empty", env)
		}
		fg, err := forge.NewGitHub(token, api(host))
		if err != nil {
			return engine.ForgeInstance{}, err
		}
		return engine.ForgeInstance{Host: host, Forge: fg, Git: forgeWorkspace(root, token, author, host), Tracker: forge.IssueTracker(fg)}, nil
	}
}

// newTracker builds a tracker the configuration repository declares (ADR-003). GitHub's issues
// come with its forge (forges:), and the engine itself makes the trackers with provider: github, so one
// built here is one that is not a forge.
func newTracker(name string, cfg map[string]any) (string, tracker.Tracker, error) {
	switch p, _ := cfg["provider"].(string); p {
	case "mcp":
		c, err := mcptracker.Parse(cfg)
		if err != nil {
			return "", nil, err
		}
		t, err := mcptracker.New(c)
		if err != nil {
			return "", nil, err
		}
		return t.Host(), t, nil
	case "command":
		c, err := cmdtracker.Parse(cfg)
		if err != nil {
			return "", nil, err
		}
		t, err := cmdtracker.New(c)
		if err != nil {
			return "", nil, err
		}
		return t.Host(), t, nil
	default:
		return "", nil, fmt.Errorf("provider %q: trackers here are mcp or command; GitHub's issues come with its forge", p)
	}
}
