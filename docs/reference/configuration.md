# Configuration

`config.yaml`, validated against
[`docs/schema/config.schema.json`](../schema/config.schema.json). Relative paths resolve against
the folder the file is in.

| Key | Default | Meaning |
|---|---|---|
| `version` | required | `1`. |
| `repos` | one of `repos` or `factory` | Enrolled repositories, `owner/name`. ynf reads each one's lanes from its default branch. |
| `factory.repo` | one of `repos` or `factory` | The factory's configuration repository (ADR-006), `owner/name` or `host/owner/name`. Its `factory.yaml` enrols repositories instead of `repos`, and its `lanes.yaml` lies under every enrolled repository's lanes, below. |
| `factory.path` | the root | The folder in `factory.repo` that holds the factory, such as `factories/docs`, when the repository holds more than one. No segment may start with a dot. |
| `factory.ref` | the default branch | The branch, tag or commit to read the factory at, below. |
| `images.build` | `true` | Build an agent image with `ynh image` (with `--trust` on a ynh that has the trust gate) for a lane that names no published one (`run.image`). `false` on a deployed factory, so it only runs pinned, published images. |
| `executor` | none | `inline` declares this instance runs inside containment the operator provides: the factory image run as a job (ADR-007, ADR-009). Every run then starts ynh as a process beside ynf, as `inline_user`, using the harness installed in the image; the run's folders and the repository mirror are handed to that user for the run and taken back after. The job runner provides the containment: run the image as root with `--cap-drop ALL --cap-add SETUID --cap-add SETGID --cap-add CHOWN --security-opt no-new-privileges`, and a network policy allowing the forge, the model API and the lane's hosts. Never set it outside such a container. |
| `inline_user` | `ynh` | The user inline runs run as. It must not be the user ynf runs as, so the run cannot read ynf's environment or token. |
| `store` | `sqlite://state.db` | Where state lives (ADR-004): `sqlite://<path>`, or `s3://bucket/prefix?region=…` for state that outlives the process (CI, the hosted service), with credentials from the AWS chain; `endpoint=` and `path_style=true` point it at MinIO or another S3. `dynamodb://` is not built yet. |
| `work_dir` | `work` | Repository mirrors and per-step worktrees and run folders. |
| `owner` | `ynf@<host>/<pid>` | This instance's name in leases. |
| `github.token_env` | `GITHUB_TOKEN` | The variable holding the forge token; `gh auth token` if unset. |
| `github.author` | `ynf <ynf@users.noreply.github.com>` | The git author of ynf's commits: `{name, email}`. |
| `lease.ttl` | `90s` | How long a claim lasts without renewal (ADR-005). |
| `lease.heartbeat` | `30s` | How often a holder renews. Must be shorter than `ttl`. |
| `poll.ci` | `30s` | How often a proposed item's checks are probed. |
| `poll.review` | `5m` | How often an item in review is probed for merge, close or review, and an escalated or quarantined item with a pull request for merge or close. |
| `memory.provider` | detected | `ynm`, or `none` to switch memory off. Without a `memory` block, ynf uses ynm when it is on PATH **and** a store is present (ADR-012): ynf looks where ynm itself writes, in ynm's order: the project store, a `.ynm/` at the root of the git repository the directory ynm runs from (`memory.cwd`, else where ynf runs) is in, or at the main repository's root for a linked worktree; then the user's store, `$YNM_HOME` when that is set and `~/.ynm/` only when it is not. The search never walks above the repository root, outside a repository there is no project store, and `~/.ynm/` is never found as a project store, nor consulted when `YNM_HOME` is set, even if that folder is missing. With the binary and no store, memory stays off and `ynf doctor` says why on its `memory` line, naming the store it found (project or user, and whether from `YNM_HOME`) or where it looked. Setting `provider: ynm` turns memory on without that check. Finding the binary is PATH only. ynf writes what only it can see: one `ynf.failure.v1` record per occurrence of a failure signature (steps are not written; ynf's own store is the run history). It never puts memory into an agent's task: a harness that wants memory connects its agent to ynm itself (ADR-008). |
| `memory.namespace` | `factory/{repo}` | Where a repository's memories go; `{repo}` is `host/owner/name`, so the same `owner/name` on two forges never share one. |
| `memory.cwd` | where ynf runs | With `transport: cli`, the directory ynm runs as if from, which decides its store: your own on a laptop. |
| `memory.transport` | `cli` | `cli`, the ynm CLI; or `http`, a hosted ynm's MCP endpoint, the shared store for a pool of workers or CI, where many writers go through one server (ADR-008). |
| `memory.endpoint` | none | The hosted ynm's MCP endpoint, for `transport: http`. |
| `memory.token_env` | none | The variable holding the bearer token for `transport: http`, such as a machine token from your identity provider's client-credentials grant; its subject is the writer in ynm's audit log. A shared static token names no one, so every worker's writes are recorded as `token:static`; records still land in ynf's namespace. ynf refuses to start without it. |
| `memory.level` | `personal`; `distributed` over http | The level ynf writes at. A shared store keeps nothing at the personal level, so writes to one say `distributed`. |
| `telemetry.spool` | none | The spool root (ADR-011), relative to the file's folder. ynf writes its own telemetry to `factory/` under it, gives each run a folder at `runs/<run id>/` and a manifest at `manifests/<run id>.json`, and starts each run with `YNR_SPOOL` set to its own folder. Put it on a filesystem of its own, apart from `work_dir` and the store, such as a tmpfs (ADR-007). With the collector off, ynf keeps `runs/` within a limit ([Run folders under the spool root](#run-folders-under-the-spool-root)). Without it, ynf writes where the environment says, as [See ynf in OpenTelemetry](../how-to/see-ynf-in-opentelemetry.md) describes. |
| `telemetry.run_quota` | `64MiB` | How large a run's folder may grow (`KiB`, `MiB` or `GiB`). Where the host allows it the folder is a volume of its own of that size, and a write past it fails, and a volume left by a ynf that was killed is cleaned up by the next job at its start, which keeps its spool files in the run capture first; elsewhere ynf removes the largest files from it, which bounds a flood but is not a hard limit. ADR-007 says which executor and host gets which. The size is also written to each run's manifest as `run_quota_bytes`, and `ynr serve` stops reading a run folder that exceeds it. |
| `telemetry.collector.enabled` | `false` | Start `ynr serve` on the spool for the length of a factory job (below). Off by default, and never turned on because `ynr` was found (ADR-012). Needs `telemetry.spool`, `collector.id` and an upstream. |
| `telemetry.collector.id` | required when enabled | The collector's identity: the runner pool or the host the job runs on, stable from one job to the next. Never the job's own id. Lower-case letters, digits, `.`, `_` and `-`, as `ynr serve` asks. |
| `telemetry.collector.instance` | none | The job within the pool, such as a CI run id (a string: quote a number). It is recorded as data on what the collector ships, not as identity. |
| `telemetry.collector.upstream` | the operator's endpoint | The OTLP/HTTP endpoint `ynr serve` ships to. When it is not set, ynf uses `OTEL_EXPORTER_OTLP_ENDPOINT` (or a signal's own endpoint, `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` and the others, with its `/v1/<signal>` path taken off), then `YNR_UPSTREAM`. `ynr serve` needs one until it has an object store of its own, so a collector that is enabled with none fails at config load, saying so. The endpoint's headers are not passed on. |
| `telemetry.collector.archive` | `30s` | How long `ynr serve` has at a job's end, after `SIGTERM`, to ship what is left. |

A write ynm cannot take is not lost and does not stop a step: it waits in ynf's own store, up to
1000 records (then the oldest are dropped, with a warning), and is sent, oldest first, before the next
write and on every sweep. `ynf doctor` reports what is waiting.

What ynf writes to memory, and why it never decides anything with it, is in
[Learning from failure](../explanation/learning-from-failure.md): one
[`ynf.failure.v1`](../schema/memory/ynf.failure.v1.schema.json) record per occurrence of a failure
signature, tagged `ynf.failure.v1` and `occurrence`. A record carries what the run reported about the
failure, so reflection can explain it: the outcome, exit code and the cap that bound the run, the
failing sensors or CI checks by name, the harness, and an excerpt of the run's own message, scrubbed
of secrets and cut to 1 KiB. It holds no ticket text and no prompt. Each run's model, effort, turns, tokens and cost stay in ynf's
own store, where `ynf stats` reads them.

## Token scopes

ynf reads `GITHUB_TOKEN` (or the variable `github.token_env` names, or `gh auth token`). With a
classic token:

| Scope | Needed for |
|---|---|
| `repo` | Everything ynf does: searching and reading issues, pull requests, checks and files, labelling and commenting, pushing its branches and opening pull requests. |
| `workflow` | Only to push a change to a workflow file under `.github/workflows/`. GitHub refuses such a push without it. ynf's diff gate refuses workflow changes in a lane's pull request anyway, so a factory does not need it; the sandbox's setup does, to push its own workflows. |
| `delete_repo` | Only the sandbox's clean-up (`make -C sandbox reset` and `destroy`), which deletes the repositories it created. ynf itself never deletes one. |

Fine-grained tokens have not been tried. From the calls ynf makes, one would need these
repository permissions, which is a reading of the code and not a tested list:

| Permission | Why |
|---|---|
| Metadata: read | Repositories and branches. |
| Contents: read and write | Reading lanes and files; pushing ynf's branches. |
| Pull requests: read and write | Opening, finding and reading pull requests and their reviews. |
| Issues: read and write | Reading tickets, labels, comments and search; labelling and commenting. |
| Checks: read | Check runs on a head commit. |
| Commit statuses: read | Commit statuses on a head commit. |
| Actions: read | A failed job's steps and log, to [tell a fix run what failed](lanes.md#what-a-run-is-told-about-failed-checks). Without it the run is told the log could not be read. A classic token's `repo` covers this. |
| Administration: read | Branch protection's required checks. Optional: without it ynf reads the rulesets, and when neither can be read every check gates a pull request (`ynf doctor` says so). |

## ynf's own files in the spool

With no `ynr serve` running, nothing ships or deletes what ynf writes, so ynf keeps its own files
within a limit: **256 MiB and 50,000 files in each folder it writes to**, which is the laptop's
`local/` or a spool root's `factory/`. Over either, it removes its oldest files, down
to nine tenths of both.

- The limit is checked after a write and at exit, at most once an hour, so a folder can pass it by
  up to an hour's writing.
- A file still open and written to in the last 7 days counts towards the limit and is never removed
  by that check, so many killed processes can pass it for a while.
- One process's files are also held to 64 MiB: past that it removes its own oldest closed file.
- Every removal is counted in `.ynf.trim` in that folder, one JSON line for each pass:
  `{"pass","at","files","bytes","through"}`. A pass counts files before it removes them, so one
  that removes fewer adds a second line with the same `pass`, which is the true one.
- Only ynf's own files are removed, and only in a folder named `local` or `factory` that is not
  inside `runs/` or `services/`. Another folder named by `YNR_SPOOL` is left alone.

To turn recording on for a laptop, create the folder once, with `ynr init` (ynr 0.7.0 or later), or
where `ynr` is not installed:

```bash
mkdir -p -m 700 "${XDG_STATE_HOME:-$HOME/.local/state}/ynr/spool/local"
```

## Run folders under the spool root

With `telemetry.collector.enabled` off, a run's folder and manifest stay under the spool root after
it ends, so that a `ynr serve` of your own can ship them. ynf keeps them within a limit: at the end
of a run, while `runs/` holds more than 256 MiB or 50,000 files, it removes the oldest ended runs,
each with its manifest. This limit is for `runs/` alone: it does not count `factory/`, which has
[its own](#ynfs-own-files-in-the-spool).

- A run has ended when ynf marked it so, with `manifests/<run id>.ended`. A run with no mark, such
  as one whose ynf was killed, counts as ended once nothing in its folder has been written to for 7
  days. A run that is still going is never removed.
- A run whose folder holds no files is skipped: its folder, manifest and mark stay, whatever the
  limit. That includes a run a `ynr serve` of your own has shipped and deleted the files of.
- A run ynf cannot remove in full, such as one with a file in a folder ynf may not write to, is
  marked with `manifests/<run id>.stuck`. The next oldest run goes in its place, and ynf tries the
  marked one again after 7 days.
- Each removal is counted in `manifests/.ynf.trim`, one JSON line for each pass:
  `{"pass","at","files","bytes","through"}`, where `through` is the modification time of the newest
  file removed. A pass counts runs before it removes them, so one that meets a run it cannot
  remove adds further lines with the same `pass`; the last line of a pass is the true one. Where a
  line cannot be written, nothing more is removed.
- Removing a run loses what nothing has shipped, apart from what is in the run capture.
- With the collector on, ynf removes no run folder: `ynr serve` ships the files. It also removes
  none while a `ynr serve` it started is running.

A run whose folder is a volume of its own (`telemetry.run_quota`) leaves neither folder nor
manifest behind: both are removed when the volume is taken away.

## A factory job with the collector on

With `telemetry.collector.enabled`, a factory job starts `ynr serve` on the spool and stops it at
its end (ADR-011). The commands that count as a factory job are the ones that do factory work for
as long as they run: `ynf sweep`, `ynf serve`, `ynf handle` and `ynf shadow run`. `ynf start` is a
person's own, attended command and starts no collector; nor does a command that only reads or
records.

```yaml
telemetry:
  spool: /var/spool/ynf        # a tmpfs or a volume of its own
  run_quota: 64MiB
  collector:
    enabled: true
    id: gha-linux-pool         # the runner pool, not this job
    instance: ${CI_RUN_ID}     # written by whatever renders the file
    upstream: https://otel.example.com
```

The job runs `ynr serve --spool <spool> --collector-id <id> [--collector-instance <instance>]
--upstream <endpoint>`. With the collector on, **the spool wins**: ynf writes its own telemetry to
`factory/` whatever `OTEL_EXPORTER_OTLP_*` says, and every run starts without those variables, so
the operator's endpoint is honoured at the edge by `ynr serve`'s upstream and no run needs a way
to reach it. At the job's end ynf waits for `ynr serve` to ship and delete the closed files left in
the spool, stops it with `SIGTERM`, gives it the rest of the archive time to ship, and then copies any spool file still in `runs/` or `factory/` into the run capture (ADR-010):
into the step's `spool/` folder for a run's own, and `<work_dir>/spool-capture/<time>/` for the
rest.

If `ynr` is missing, or does not start, or ends while the job runs, the job logs that plainly and
carries on: telemetry never fails the factory. `ynf doctor` says the same. A job killed with
`SIGKILL` leaves its `ynr serve` running; the container a job runs in ends it.

## Detecting ynr

`ynr` is an optional tool, found the way ynh is: `ynr` on the `PATH` ynf is given, and nowhere
else, asked with `ynr info --format json`. `ynf doctor` shows what it found. Finding it starts nothing: only
`telemetry.collector.enabled` starts `ynr serve`, and only for a factory job.

## The configuration repository

A factory's configuration lives outside the repositories it works on, in a repository of its own,
read from its default branch, unless `factory.ref` says otherwise, at a resolved commit (ADR-006), in its factory folder
(`.agents/factory/`, or a fallback).

One repository can hold several factories, each in a folder of its own. `factory.path` says which
one this ynf runs, and the factory folder is then looked for under it and nowhere else:

```yaml
factory: { repo: example-org/factories, path: factories/docs }
```

`factory.ref` reads the factory at a branch, tag or commit instead of the default branch, to try a
change before it is merged, or to pin a factory to one version:

```yaml
factory: { repo: example-org/factories, path: factories/docs, ref: feat/new-lane }
```

A branch or tag is resolved to a commit afresh each time ynf reads its policy; only a full commit
SHA never moves. **A factory at a ref may be running rules nobody has reviewed:** anyone who can
push to that branch can change which tickets are worked on, and how. `ynf doctor` and `ynf lanes
show` say when the factory is not from the default branch, and every decision records the ref as
`config_ref`.

Both are only for the configuration repository: an enrolled repository's own `lanes.yaml` is
always read at its root, from its default branch. The factory folder holds:

- `factory.yaml`, validated against [`docs/schema/factory.schema.json`](../schema/factory.schema.json):
  `version: 1`, the enrolled `repos`, and the `trackers` and `forges` the factory works with.
  `escalations: {repo: <owner/name>}` names the repository where ynf opens an issue to tell a
  person of an escalation that a ticket cannot take ([Telling a person](lanes.md#telling-a-person));
  make it private. `ynf doctor` warns when it is public, or archived, or has issues switched off,
  or cannot be read; it cannot tell whether the token may write issues.
  It may also give a `title` and a `description`, both text, which name the factory for a tool to
  show (`ynf factory show --file` reports them, and [`factory edit` and `factory init`](cli.md#creating-and-editing-a-factory) set them). ynf does not act on them, and a file without them
  behaves the same.
  A forge besides the default one, such as a GitHub Enterprise Server, is declared by name with
  `provider: github`, its `url` and the `token_env` holding ynf's token for it; its repositories
  are enrolled as `host/owner/name`, and everything about them (searches, clones, pushes, pull
  requests, labels, webhooks) goes to that forge with that token.
  A tracker that is not a forge, such as JIRA Cloud or Data Center, is declared by name with
  `provider: mcp`: its `site`, its MCP `server` (a `command` started with only PATH, HOME,
  `YNR_RESOURCE_ATTRIBUTES` when ynf has it, and the variables in its `env`, or a `url` with a `token_env` bearer token), the tool and arguments
  for `get`, and for `comment` and `label` where the tracker takes those writes, CEL `fields` that read the get tool's result (`title`,
  `body`, `labels`, `status`, `repo` when the ticket names its repository in a structured
  field, and `comments`, a list of the text of each of the ticket's comments), and `closed_when`. ynf calls the tools directly, with no model, using its own
  credentials. A reference may use the tracker's name, `jira/PLAT-881`; the item is stored by the
  tracker's host. A new item that `ynf start` creates from such a reference records the name, and
  `ynf ticket` reads with that tracker; an item already tracked keeps the one it has. A ticket that
  names its repository must agree with `--repo`.
  Map `comments` so a retried step never comments twice: ynf posts a comment only if none of
  those texts contains its hidden marker, as it does on GitHub. Without `comments` it cannot
  tell, and a retried step may post the same comment again.
  For lanes with a [`tracker` intake](lanes.md#intake), add `search`, a tool and arguments that
  find work, and `hits`, CEL that reads its result: `list` (the hits, from `result`), `key` (a
  hit's ticket key, from `hit`) and, if the tool pages, `next` (the next page, from `result`:
  null or `""` after the last). In `search`'s arguments `{repo}` is replaced by the repository as
  it is enrolled, and a string that is exactly `{page}` by the next page; that argument is left
  out of the first call. `next` and `{page}` go together. At most 10 pages are read, and ynf warns
  when there are more. `get` is still read before every decision.
  `done` is `merged` (the default) or `cleared`: see [When work is done](lanes.md#when-work-is-done).
  With `cleared`, `recheck_after` (a duration, default `24h`) is how long after a merge the ticket
  may stay open before a new round, and `fields.checked_at`, an RFC 3339 time or null, says when
  the signal was last checked, so a new round also waits for a check later than the merge.
  A source with no MCP server is declared with `provider: command`: its `site`, its `command`
  (a program and its first arguments) and the `env` it is given; `comment: true` and
  `label: true` where it takes those writes; `done` and `recheck_after` as above, with
  `reports_checked_at: true` where its `get` says when the signal was last checked. ynf runs
  `<command> search <host/owner/name>`, `get <key>`, `comment <key>` and `label <key>` without a
  shell, once for each call, with JSON on stdin and stdout to
  [`command-tracker.schema.json`](../schema/command-tracker.schema.json). The program gets only
  PATH, HOME, the variables in `env` and, when ynf has them, `YNR_RESOURCE_ATTRIBUTES` and the
  trace context. A non-zero exit is an error, never an empty result. It can always search. See
  [Connect a tracker](../how-to/connect-a-tracker.md#a-source-with-no-mcp-server-a-command).
  A tracker with `provider: github` and `source: code-scanning` takes the code scanning alerts of
  each enrolled repository, through that repository's forge and ynf's token for it, and has none
  of the settings above but `recheck_after`: `min_severity` (`low`, `medium`, `high`, the default,
  or `critical`) is the lowest security severity level taken, and an alert with none is left out;
  `group_by` is `rule` (the default: one job holds every open alert of a tool's rule) or `alert`.
  A reference to one of its jobs is `<name>/<key>`, on the forge of the enrolled repository the
  key names; when that `owner/name` is enrolled on two forges it is refused, and `<host>/<key>`,
  which reads with `ghcodescan`'s settings, names one.
  It takes no comments or labels and is always done when the alerts clear: a job is open while any
  alert in it is open, a new round also waits for an analysis of the default branch later than the
  merge, and alerts that cannot be read (403 or 404) are an error. The name `ghcodescan` works
  with the defaults when undeclared: see [Fix code scanning
  alerts](../how-to/fix-code-scanning-alerts.md).
  A tracker with `provider: github` and `source: dependabot` takes the open Dependabot alerts that
  have a patched version, one job per package, and has `recheck_after` alone. `source:
  secret-scanning` takes the open secret scanning alerts, one job each, has no settings and is only
  for a [`notify` lane](lanes.md#a-lane); ynf always asks GitHub to hide the secret. Neither takes
  comments or labels, both are done when the alerts close, and alerts that cannot be read are an
  error. The names `ghdeps` and `ghsecrets` work with the defaults when undeclared: see [Fix
  Dependabot alerts](../how-to/fix-dependency-alerts.md) and [Be told of leaked
  secrets](../how-to/be-told-of-leaked-secrets.md). `source: issues` takes a repository's open
  issues matching `query`, which it must be given, and takes comments and labels as the forge's
  issues do: see [Connect a
  tracker](../how-to/connect-a-tracker.md#github-issues-matching-a-query).
  These are declared only here: they carry credentials and decide which repositories ynf
  touches, so a target repository can never declare or change them.
- `lanes.yaml`, optional: lanes and defaults for every enrolled repository. A target repository's
  own `lanes.yaml` lies over it key by key and wins: maps merge, anything else is replaced, so a
  repository can change one value, add lanes, or turn one off with `enabled: false`, and a
  repository with no `lanes.yaml` of its own gets these alone. The merged result is what is
  validated.

Every decision records the commits both layers were read at, and `ynf lanes show` gives the
source of every value, `config@<sha>` or `repo@<sha>`.

## Detecting ynh

A lane that omits `run.runner` runs as ynh when it has a `ynh` block and ynh is detected on the
host, else as its `command` block (ADR-012); with neither it is refused with `operator_error`. ynh
is detected when `ynh version --format json` answers with capabilities 0.9.0 or later, using
`ynh` on the `PATH` ynf is given, and nowhere else. It is checked once per process, always on the
host, including for a lane whose run is in a published `run.image`. A lane that names `runner: ynh`
never falls back: where ynh runs on the host and is missing, the run is refused. Each run record
says `runner_detected` and the ynh version, and `ynf harness` and `ynf lanes show` say what an
unnamed runner resolves to here.

ynh also lists `features` in that answer, such as `agent-run-harness-path` and
`agent-run-fetches-includes`, and ynf gates on those by name, never by comparing versions. A ynh
that lists none (before 0.12.0) has none. `ynf doctor` shows them on the ynh line, and the run record
keeps them as `runner_features` for a run that was detected or ran a folder by path. With
`agent-run-harness-path`, a harness folder on `process` or `inline` is passed to `ynh agent run
--harness` as a path and not installed; without it the folder is installed into the run's own ynh
home, as a pin always is (see `run.ynh.harness` in the [lanes reference](lanes.md)).

**Where an include is fetched.** With `agent-run-fetches-includes`, `ynh agent run` clones a
harness's git includes itself, at run setup, before the worker starts. That network access is
inside the run, not a step of ynf's. On `process`, which is uncontained, it is the host's own
network. On `inline`, the job runner's network policy applies, so the lane's egress has to allow the
hosts the includes name (ynh reaches only those), and a fetch that fails stops the run before any
worker starts with an error beginning `fetching includes`. The clones go to the run's own ynh home
and the operator's is never read or written. On the install path (a ynh without the feature, or a
pin) the includes are fetched by `ynh install` on the host before the run, as the pin's repository
is. An include from a local repository (`file://` or a path) needs no network at all, which is how
`make fullchain` proves it.

A lane with both blocks can name each one's image: `run.command.image` is used when it resolves to the
command runner and wins over `run.image`; when it resolves to ynh it is ignored, and ynh uses
`run.image` or the image it builds from `ynh.base`.

## Where the file is found

The first of these that has `config.yaml`; any later one is shadowed and `ynf doctor` says so:

1. `~/.agents/factory/`
2. `~/.ynh/ynf/`
3. `~/.ynm/ynf/`
4. `~/.ynf/`

## The factory image

`make factory-image` builds ynf's factory image (ADR-009): ynh's image at the version
[`images/factory/versions.env`](../../images/factory/versions.env) pairs, with this checkout's ynf
and that ynm. `YNH_SRC=<ynh checkout>` and `YNM_SRC=<ynm checkout>` build dev versions in instead;
`FACTORY_IMAGE` names it (default `ynf-factory:dev`). A release publishes it as
`ghcr.io/eyelock/ynf-factory:<version>` for amd64 and arm64.

Harness images built on it with `ynh image <harness> --base ynf-factory:<version> --entrypoint
agent` are the factory flavour: run one as a job with `--user root --entrypoint ynf`, the
capabilities above, a config with `executor: inline`, and `ynf start` or `ynf handle`.
`make -C sandbox e2e-factory` is the acceptance test of exactly that.
