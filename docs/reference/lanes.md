# Lanes

`.agents/factory/lanes.yaml` on a repository's default branch, validated against
[`docs/schema/lanes.schema.json`](../schema/lanes.schema.json). The design is
[ADR-006](../adr/006-decider-and-lane-policy.md); this page says what each key does and what is
carried out today.

`ynf lanes show --file <path>` shows a lanes file on this machine, with the source of every value
that applies to each lane: see [Showing local files](cli.md#showing-local-files). `ynf lanes edit`,
`set`, `unset` and `remove` change one, leaving the rest of the file as it was: see
[Editing a lanes file](cli.md#editing-a-lanes-file). `ynf lanes add` adds a lane, switched off, from a
built-in starter or a copy: see [Adding a lane](cli.md#adding-a-lane).

## A lane

| Key | Meaning | Today |
|---|---|---|
| `kind` | `originate` (ynf opens the branch and pull request), `adopt` (someone else's pull request) or `notify` (nothing runs: see [Notify lanes](#notify-lanes)) | all three. An adopted pull request is watched until its guard holds, never adopted from a fork or while a draft, and gets ynf's commit pushed on top, never forced; if the author pushes while ynf works, ynf starts again from their new head |
| `enabled` | `false` switches the lane off: its items are tracked and ignored | yes |
| `intake` | Where work comes from: see [Intake](#intake) | `github.search` and `tracker`, each with `every` or `cron`; GitHub webhooks (`ynf serve --listen`, `ynf handle`) step tracked items at once and sweep for new ones; `jira.search` and topics are read and skipped |
| `guards.eligible` | A CEL expression over structured facts; false means ignored | yes |
| `run.runner` | `command` or `ynh`. Omit it and ynf chooses (ADR-012): `ynh` when the lane has a `ynh` block and ynh is detected on the host, else the lane's `command` block; with neither, the lane is refused with `operator_error` before anything runs. A lane that omits it needs a `ynh` block, a `command` block or both | both. ynh is detected when `ynh version --format json` answers on `PATH` with capabilities 0.9.0 or later, checked once per process, on the host even when the run is in a published image. A lane that names `ynh` never falls back: with no usable ynh where it runs on the host (an image ynf builds, `process`, `inline`) it is refused. The run record says `runner_detected`, the ynh version and the features ynh listed (`runner_features`), and `ynf doctor` shows them; `ynf harness` and `ynf lanes show` say what an unnamed runner resolves to here. On docker, a `ynh` lane runs in an agent image ynf builds from the harness with `ynh image --entrypoint agent` (ynh on PATH; with `--trust` on a ynh that has the trust gate, capabilities 0.11.0 or later, and the image's tag changes with it, so an image baked without the acceptance record is rebuilt once), or `run.image` |
| `run.executor` | `docker`, `process`, `ecs`, `k8s-job`, `ci-inline` | `docker`; `process` with `--interactive` |
| `run.image` | The container image a run uses: the command's, or a published agent image for ynh | yes |
| `run.command.image` | The image the command runs in; when the lane resolves to the command runner it wins over `run.image`, and when it resolves to ynh it is ignored, so a lane with both blocks can name each one's image | yes |
| `run.egress.allow` | Hosts a run may reach | yes: an empty list is no network at all; otherwise an internal network whose only way out is ynf's allow-list proxy. Each denied host is recorded on the run and counted as `sig/egress/denied/<host>` |
| `run.command.argv` | The command, run without a shell; `{label.<prefix>}`, `{task_file}`, `{run_dir}` are filled in | yes |
| `run.command.image_user` | `true` keeps the image's own user and home on a docker executor, as a ynh-built agent image does, instead of running as ynf's user. ynf finds that user's id from the image and names it in the run's spool manifest, so `ynr serve` reads what the run writes there. Default `false` | yes |
| `run.command.result_file` | A file the command writes with `{outcome, detail, model, session, title, description}`; the last two say what the change is ([Pull request title and description](#pull-request-title-and-description)) | yes |
| `run.env` | Variables passed into every run by name, whichever vendor it uses, such as a repository token; values never logged. Each must be set where ynf runs: see [A missing or rejected key](#a-missing-or-rejected-key) | yes |
| `run.ynh` | `harness`, `vendor`, `vendors`, `base`, `focus`, `profile`, `sandbox`, `model`, `effort` (`low`, `medium` or `high`; needs ynh 0.10.0 or later), `budgets`, `sensor_scope` (each sensor's declared command narrowed: a path word replaced by one beneath it, or paths appended; a declared command's leading `NAME=value` environment assignments are kept exactly as the harness writes them, expansions included, and a scope that adds, drops, reorders or changes one is refused; anything else is refused before the run), `telemetry_relay`. `harness` is one of three things. The id of an installed harness (`local/chain@1.0`, or `local/chain` with no version): in an image (docker with `run.image`, or `ci-inline`) the image's own ynh reads the harness and its `focus`, so a lane there may carry one. On the host (the `process` executor) ynf never reads an installed id, so the lane cannot carry a `focus`: a run refuses it, and `ynf lanes validate` refuses an id written with a version (`focus "tidy": the harness local/chain@1.0 cannot be read, so its focus cannot be resolved`). An id with no version looks like a folder path, which only a run can tell apart, so `validate` leaves that case to the run. To run a focus on the host, use a folder in the repository or a pinned harness. An installed id is read from a ynh home that depends on the executor. On `process` it is the operator's: the `YNH_HOME` of the environment ynf runs in, else `$HOME/.ynh` (the run keeps `YNH_HOME` and `HOME` from the host). On `inline` it is the harness installed in the factory image, read from the run user's ynh home there (`HOME` is that user's home, and `YNH_HOME` is not passed). On docker it is the harness installed in the agent image (`HOME` is the run folder's home, or the image user's with `image_user`). The folder and pinned kinds below use a ynh home of the run's own and never read any of these. A folder in the checkout, or an absolute one (`.` is the harness the repository carries): on docker it is built into an agent image (`ynh image --trust` on a ynh with the trust gate, and the image's tag changes with it, so an image baked without the record is rebuilt once); on `process`, and on `inline` when no harness is installed in the image, it runs from the folder on the host. When the host's ynh lists `agent-run-harness-path` (ynh 0.12.0 or later), ynf passes the folder to `ynh agent run --harness` as an absolute path, with `--trust` when ynh has the trust gate (capabilities 0.11.0 or later), and installs nothing: ynh reads the manifest from the folder and fetches the harness's git includes at run setup (the feature `agent-run-fetches-includes`), so a folder harness with git includes works. Either way the run has a ynh home of its own (`YNH_HOME` in the run's folder, so yours is never read or written). A path run writes `.schema-version` and the include clones under `cache/` there, and under a `sandbox` a private folder in `run/`; it writes nothing into the harness folder or `HOME`. A ynh that does not list the feature gets the install step instead: ynf installs the folder into that home (`ynh install`, with `--trust` on a ynh with the trust gate, fetches the includes too) and runs it by the id ynh gives it. A folder harness may include another repository only at a full 40-character commit SHA: ynh accepts a folder run's remote includes under `--trust` only when each is pinned so, and ynf cannot tell which includes bring commands without fetching them, so it holds every remote include to the rule. A run whose folder includes one at a tag, a branch or with no ref ends as `operator_error` naming each include, before ynh starts; `ynf lanes validate` makes the same check for a lane whose folder is in the current directory. An include of the harness's own repository is the harness's own and is not held to it. A harness ynh refuses as `untrusted` (exit 1, error code `untrusted`: something it runs was not accepted) ends as `operator_error` too, and is not retried. A folder that is there and cannot be read, such as a malformed `plugin.json`, ends the run as `operator_error` with the error, and a readable one is always checked against the lane. Or `<repository>@<full-sha>` (`github.com/org/harness@0123456789abcdef0123456789abcdef01234567`, `git@github.com:org/harness@<full-sha>`, `file:///srv/harness.git@<full-sha>`), a harness pinned from git at a 40-character commit SHA, on `process` and `inline` only. A tag, a short SHA and a branch are refused, because each can name another commit tomorrow and ynh's trust gate accepts only a full SHA: the refusal resolves the ref and prints the full SHA it points to now (`v1.2.0 is a tag ... v1.2.0 points to <40 characters> now: write the pin as <repository>@<40 characters>`), so a lane file is fixed by copying it. A `host/path` repository is taken as `https://host/path`: ynf makes it that before checking the ref or giving it to ynh, and a URL, an scp-style address and a `file://` URL are used as written. ynf has ynh install exactly that (`ynh install <repository> --ref <full-sha> --trust`; `--trust` goes only to a ynh that has the trust gate, capabilities 0.11.0 or later, and has ynh record that the operator's lane accepts what the harness runs) into the run's own home, reads the manifest, focus and budgets from what ynh installed, checks the lane against them, runs it by its id, and records the harness, version and commit in the run record (`harness`, `harness_sha`, `harness_pin`, as the lane wrote it; `harness_pin_url` adds the `https://` form when the lane wrote `host/path`); nothing is copied into the target repository. A folder run on the host (`process`, or `inline` from a folder) records `harness_sha` too, the commit of the repository the folder is in (empty when it is in none). A host run (a folder or a pin) on a ynh with the trust gate records `accepted` in its run record: for each thing ynh recorded as accepted in the run's own home (the harness for a pin or an installed folder, and each remote include of a folder run), its `id`, the `commit` it was at (when ynh recorded it or the include's key names it), the `digest` of what it executes, the `commands` count and `via` (`run --trust` or `install --trust`). A folder lane on docker records neither field: its harness is built into the agent image by `ynh image --trust`, outside the run's own ynh home, so there is no commit or acceptance record to read. The refusal is made by `ynf harness`, by a run and by `ynf lanes validate`, with the same message, which reads the pin repository's refs with `git ls-remote` to tell a tag, a branch or a commit apart (a short SHA that is no ref's tip is looked up in a copy of the repository's history fetched without file contents). A run refused this way ends as `operator_error`. A pin always takes the install step, whatever ynh lists. The install fetches the repository, so it happens on the host before the run starts and the run's egress is never asked for it; under `inline` the job's own network policy applies to it. On docker a pinned harness is refused with `operator_error`: use a folder in the repository, or `run.image`. A local repository needs a `file://` URL, because ynh refuses `--ref` for a path. `ynf lanes validate` and `ynf lanes show` list each lane's pin (`validate` first reads the pin repository's refs, so it needs the network and the access to that repository for a pinned lane), and `ynf harness` installs it into a temporary home and says what it resolves to | yes; `vendor` and its API host are in the next row |
| `run.ynh.vendor` | The vendor CLI that runs the agent: `claude`, `codex`, `cursor` or `opencode`. ynf passes it to `ynh agent run` as `--backend`, on the host and in an agent image. The API host of the vendor is allowed through the egress proxy without being listed: `api.anthropic.com` for `claude`, `api.openai.com` for `codex`, `api2.cursor.sh` for `cursor`. `opencode` has no single API host, since it depends on the model provider it is set up with, so an `opencode` lane lists those hosts in `run.egress.allow`. For a lane with no `vendor`, ynf passes `--backend claude` and allows `api.anthropic.com`, so `claude` runs whatever `YNH_VENDOR`, the harness's `default_vendor` or your ynh configuration says. `lanes validate` and `lanes show` give the note `vendor_not_set` for it: set `run.ynh.vendor` to name the agent | yes |
| `run.ynh.vendors` | The vendors a ticket may use, each with the names of the variables its runs need: see [Vendors, models and effort](#vendors-models-and-effort) | yes |
| `defaults.ynh` | `vendor`, `model` and `effort` for every lane in the file on the ynh runner: see [Vendors, models and effort](#vendors-models-and-effort) | yes |
| `run.ynh.telemetry_relay` | `true` sets `YNH_TELEMETRY_RELAY=1` for the lane's runs, so `ynh agent run` starts `ynr relay` beside the vendor CLI, which exports only over the network, and the relay writes what it receives into the run's own spool folder (ynr ADR-004). It needs `telemetry.spool` in ynf's configuration (ynf logs a warning when it is on and there is none), and `ynr` in the run's image or on its `PATH`. A lane that names `runner: command` refuses it at load; a lane with both blocks keeps it for when ynh runs. Default `false` | yes |
| `when` | Reactions to `converged`, `ci_failed`, `no_ci`, `changes_requested` and `outcome.<name>`. `no_ci` takes an `action` only, `escalate` by default | `open_pr` (originate), `push_commit` (adopt), `escalate`, `quarantine`, `comment`, `close`, `retry`/`then`, `resume_with`/`max`; `request_review` escalates |
| `pr.allowed_paths` | The diff gate refuses changes outside these | yes |
| `pr.protected_paths` | Refused as well as the built-in protected paths | yes |
| `pr.append_only_paths` | A path matching one may be added but not modified, deleted, renamed or changed in type. Protected paths still win | yes |
| `pr.review_paths` | When a run changes one of these, the pull request is labelled `ynf:review-paths` and its body lists the paths touched. Routing only; nothing is refused | yes |
| `pr.draft` | Open pull requests as drafts | yes (default `true`) |
| `stop` | Stop conditions (ADR-010) | `max_open_proposals` holds new work while that many proposals await review; `yield_floor` pauses the lane once `min_sample` (default 20) proposals are decided below it; `review_time_ceiling` and `escaped_defects` not yet |
| `labels` | What ynf writes on the ticket as the item moves (ADR-003) | `on_claim` (taken on), `on_propose` (pull request open), `on_review` (CI green), `on_escalate` (escalated or quarantined) and `on_done` (done or closed: on merge for a tracker done when merged, the default; for a `done: cleared` tracker a merge does not apply it, only the signal clearing or the item closing does), each `{add: [...], remove: [...]}`, written through the ticket's tracker as the item enters the state. Remove the triggering label in `on_claim` so nothing finds the ticket twice. A failed write is logged and recorded, never fatal. Each reaction falls back to `defaults.labels` on its own |
| `attempts` | Runs that never finish before the item is quarantined | yes (default 3) |
| `retention` | How long a step's run folder under `<work_dir>/steps` (task text, trajectories, logs, the run's ynh home) is kept before ynf removes it. Removal happens at the start of each sweep. A duration. `seen/` dedupe keys are separate: they expire 7 days after first seen (ADR-003) | yes (default `90d`, ADR-010; `defaults.retention` applies when the lane sets none) |
| `no_ci_after` | How long a proposed head commit may have no check or status at all before the item reacts with `when.no_ci`, which escalates unless the lane says otherwise. A duration; `0s` switches it off | yes (default `30m`; also in `defaults`) |
| `id` | The lane's own id in telemetry, which stays fixed if the repository that defines it moves. Without one, a lane's id is where it is defined, host first, then its name: `github.com/example-org/factory-config#lint-paydown` for a lane in the configuration repository (wherever a repository overrides it), with the factory's folder after the repository when it has one (`github.com/example-org/factories/factories/docs#typos`), `github.com/eyelock/ynh#docs-refresh` for one the repository defines itself (ADR-006). Letters, digits and `. _ ~ : @ / # -` | yes |

## Notify lanes

A lane of kind `notify` runs nothing: it has `intake`, and may have `guards`, `labels` and
`enabled`, but no `run`, `when` or `pr`. Each new job tells a person once, on the ticket where it
takes comments and otherwise as [Telling a person](#telling-a-person) says. The item is then
`escalated` until its ticket closes, when it is `closed`. A person who could not be told is tried
again every [`poll.review`](configuration.md). `ynf start` does not take work for a notify lane.
The `ghsecrets` tracker is refused on any other kind.

An item made before its lane was changed to `notify` still reaches its end, and nothing more is run
or pushed for it. One with a pull request is checked every `poll.review` until that merges or closes,
then ends as it would have; a merged one whose signal has still to clear waits for it, and a new
round tells a person. One left `running` with no pull request is told to a person instead.

## Vendors, models and effort

```yaml
defaults:
  ynh: {vendor: claude, model: balanced, effort: medium}
lanes:
  tidy:
    run:
      env: [GH_READ_TOKEN]          # every run
      ynh:
        harness: .
        vendors:                    # what a ticket may use
          claude: {env: [ANTHROPIC_API_KEY]}
          codex: {env: [OPENAI_API_KEY]}
```

## Intake

Each entry of `intake` is one source of work. A sweep looks at the two kinds below.

```yaml
intake:
  - github.search: 'repo:example-org/payments is:issue is:open label:"ynf:lint"'
    every: 15m
  - tracker: jira        # a tracker of factory.yaml that can search
    cron: 'CRON_TZ=Europe/London 0 9 * * MON-FRI'
```

- **`github.search`** is a search of the repository's forge for issues, or for pull requests in an
  `adopt` lane.
- **`tracker`** names a tracker that can search: one of the configuration repository's (an `mcp`
  tracker with [`search` and `hits`](configuration.md#the-configuration-repository), or any
  `command` tracker), a [`github` one](configuration.md#the-configuration-repository), or a built-in
  one that needs no declaring: `ghcodescan`, `ghdeps` or `ghsecrets`. The lane holds no query: finding, filtering and grouping the work are the tracker's.
  The item records the tracker's name; if that name is later removed, the tracker declared for the
  ticket's host is used. An alert job falls back to its source's built-in tracker instead. The item is still
  keyed by host and ticket key. An `adopt` lane cannot have one. With more than one repository
  enrolled, an `mcp` tracker must say whose each job is: a `{repo}` argument of `search`, or a
  mapped `fields.repo`. A `command` tracker needs neither, as each of its searches names one
  repository, and nor does a `github` tracker. A job whose ticket names another repository is
  left alone.
- **`jira.search`** is accepted and skipped, and `ynf lanes validate` says to use `tracker`
  instead.

An intake that searches takes exactly one of `every` and `cron`; `ynf lanes validate` refuses both,
or neither.

**`every`** is how often an intake is looked at. ynf records the last successful look for each
repository, lane and intake; a failed one is not recorded, so the next sweep tries again. A look
is due once 90% of the interval has passed, and the first one is immediate. `ynf sweep --now`
looks whatever `every` or `cron` says, and so does a GitHub webhook about an issue or pull request. A search
can lag a new label, so after a webhook about one that no item tracks, every sweep looks until one
has looked two minutes or more after the webhook. Changing a `github.search` query or a
`tracker` name makes it due at once.

**`cron`** says when to look, as the standard five fields: minute, hour, day of month, month and
day of week (`0` to `6`, Sunday first, or `SUN` to `SAT`). When the day of month and the day of week
are both restricted, a day that matches either one counts. It is read in UTC on every machine. A
`CRON_TZ=<zone>` prefix picks another zone, by its IANA name; ynf carries its own time zone data for a
machine that has none. A time the clocks skip over, when they go forward, is not run that day.
Descriptors such as `@daily`, an unknown zone and an expression that no date matches are refused.

A look is due when a scheduled time has passed since the last one, and several missed times make one
look. The first sweep that sees the intake, or sees its expression changed, does not look: it waits
for the next scheduled time. `ynf sweep --now` and a webhook do not wait. A changed query or
`tracker` name is a new intake, so it waits too.

Neither `every` nor `cron` wakes ynf: the look happens at the first sweep after its time, so it is as
punctual as `ynf sweep` or `ynf serve` is run.

A tracker may be unable to take comments or labels. ynf then skips that write and records it in
the item's log as not done. Work started from a prompt takes neither. An escalation or quarantine
is not dropped: see [Telling a person](#telling-a-person).

## When work is done

A tracker's [`done`](configuration.md#the-configuration-repository) says when its work is
finished. With `merged`, the default, the item is `done` when its pull request merges, and a
search that finds its ticket again does nothing.

With `cleared`, the work is finished only when the signal goes away, which ynf reads as the
ticket being closed (`closed_when`) or gone:

1. A merge moves the item to `merged`, waiting for the signal to clear. It counts as settled for
   `sweep --until-settled` and as merged in stats.
2. Signal gone: the item is `done`.
3. Still there once `recheck_after` (default `24h`) has passed since the merge, and, for a
   tracker that says when the signal was last checked (an `mcp` tracker that maps
   `fields.checked_at`, a `command` tracker with `reports_checked_at: true`), after a check later
   than the merge: a new round. It is a
   new item, `<key>/round-2`, with its own branch (`ynf/plat-881-round-2`), told which pull
   request did not clear the signal, and made once. The first item stays `merged`, with its
   history.
4. After two merged fixes that did not clear it, the item is `escalated`. If the signal has cleared
   by the time `ynf items retry` puts it back, it is `done`, with no run and no new pull request.

A search that finds a job which already has an item looks at its latest round:

| Latest round | What the search does |
|---|---|
| In progress, `merged`, `escalated`, `quarantined` or `ignored` | Nothing |
| [Dismissed](cli.md#dismissing-an-item) | Nothing, unless the job has a signal that item never held |
| `done`, or closed because the signal cleared before a pull request | A new round, when the ticket reads as open |
| Pull request closed unmerged | Nothing, unless the job has a signal that item never saw. An `mcp` tracker's jobs carry no signals, so never; a `command` tracker's carry those its `search` gives; a [code scanning](configuration.md#the-configuration-repository) job's signals are its alerts, as are a Dependabot or secret scanning job's |

## When an item is stopped

An `escalated` or `quarantined` item waits for a person, unless its pull request finishes it. If it
has a pull request, ynf looks at it again every [`poll.review`](configuration.md), and finishes the item with no command:

| The pull request | The item |
|---|---|
| Merged | As from `in_review`: `done`, or `merged` for a tracker done when the signal clears |
| Closed without merging | `closed`, and `ynf stats` counts it as rejected |
| Open, or not found | Stays as it is, and no one is told again |

An item escalated because merged fixes did not clear the signal stays `escalated`.

Switching the lane off (or removing it) does not make a stopped item `ignored`. Its pull request
still finishes it as above, with one exception: for a tracker done when the signal clears, a merge
leaves the item `escalated` or `quarantined` while the ticket reads as open. It is `done` once the
ticket is closed, and goes on to `merged` if the lane is switched back on first. The item still counts as settled for `sweep --until-settled`.

- This happens only when `ynf sweep`, `ynf serve` or `ynf handle` runs.
- An item escalated by an earlier ynf has no timer. A webhook for its pull request finishes it, or
  [`ynf items dismiss`](cli.md#dismissing-an-item) does.

## Telling a person

Where a ticket takes no comments, an escalation or quarantine goes to the pull request, as a
comment, once there is one. Before that, ynf opens one issue per item in the repository the
factory names in [`escalations`](configuration.md#the-configuration-repository), holding only the
item, the lane and a link to the ticket. The reason is not written there. For an alert job the
item and the link name the repository and what the job is grouped by (a rule, a package or an
alert number); no alert's file, line, message or secret is written. Make that repository private. With no `escalations`, the escalation is recorded as not told;
`ynf lanes validate --repo` and `ynf doctor` warn of it.

**Defaults.** `defaults.ynh` gives `vendor`, `model` and `effort` to every lane on the ynh runner: one
with a `run.ynh` block that does not name `runner: command`. For each of the three, a lane's own value
wins, then `defaults.ynh`, then the harness's own setting (`model` and `effort`), then the vendor's
default. With a configuration repository, its `defaults` and the repository's merge key by key, as the
rest of the file does. ynf passes `model` and `effort` to ynh unchanged; ynh refuses the run if it has
no model for a word, or the vendor takes no effort, and ynf records its reason.

**Model words.** ynh turns `fast`, `balanced` and `deep` into a model of the run's vendor. They need
ynh 0.19.0 or later (capabilities 0.15.0): on an older ynh, on this machine or in the agent image, a
lane using one is refused with `operator_error` before the run starts. Not every vendor has every word.
ynh 0.19.1 has these built in:

| Vendor | `fast` | `balanced` | `deep` |
|---|---|---|---|
| `claude` | `haiku` | `sonnet` | `opus` |
| `codex` | `gpt-6-luna` | `gpt-5.6-terra` | none |
| `cursor` | none | none | none |
| `opencode` | none | none | none |

A `model_tiers` entry in the harness's manifest sets a missing word or replaces a built-in one, for
example `"model_tiers": {"codex": {"deep": "<model>"}}`. `model_tiers` in ynh's `config.json` does too,
and wins over the harness's, but only in the ynh home the run reads. A folder or pinned lane run on the
host gets a ynh home of its own, so your `config.json` does not reach it, and a run in an image reads
the image's. A word with no model for the run's vendor is refused: the run ends as `operator_error`
(`model tier "deep" has no model for vendor codex`). `ynf lanes validate` does not check this. In a lane
that lists more than one vendor, use a word only if each of them has it, since a vendor's own model name
means nothing to another.

**Vendors and keys.** `run.ynh.vendors` is optional. Without it a run is given `run.env`, as before.
With it, the lane's own vendor (`run.ynh.vendor`, else `defaults.ynh.vendor`) must be named and listed,
and a run is given `run.env` and the names listed for that vendor, never one listed only for another.
ynf cannot tell which names in `run.env` are vendor keys, so move each vendor's key out of `run.env`
into its entry: whatever stays there reaches every run. The harness must list each name in its
`env_passthrough`, as for `run.env`. A repository's lanes add to the configuration repository's
`vendors` and replace the `env` list of one it names; they cannot remove a vendor.

### A missing or rejected key

The names a run is given are set in the `lanes.yaml` of the factory configuration repository, in
`run.env` or `run.ynh.vendors.<vendor>.env`; a repository's own lanes add to them. Their values come
from the environment ynf runs in. The harness must list each name in `env_passthrough`. With no
names, ynf passes a run no key.

Every name a run would be given has to be set, and not empty, where ynf runs, on either runner. If
one is not, the agent or command is not started. A key the model refuses is treated the same way on
the ynh runner, once ynh reports that authentication failed (claude and codex; a failed login of
cursor or opencode ends as `error`, which `when` reacts to). In both cases the run ends as
`operator_error`, the item is escalated with a comment naming the variables, and nothing else
happens: a `when` reaction to `outcome.operator_error` does not apply, so there is no retry, and no
failure is counted or remembered. Once the key is right, `ynf items retry <ref>` runs the item again.

A rejected key costs one run: with claude and a key that is not valid, `ynh agent run` exits 20 with
`claude: Invalid API key` and `authentication failed` in its reason, and no tokens used.

`ynf lanes validate` refuses, and `ynf lanes show` lists in `problems`, with these codes:

| `code` | The lane |
|---|---|
| `vendor_unnamed` | has `run.ynh.vendors` and names no vendor, on the lane or in `defaults.ynh` |
| `vendor_unlisted` | names a vendor that is not in its `run.ynh.vendors` |

A `guards.eligible` is compiled when the file is read, as it is when a ticket is decided. One that
does not compile, or whose result is not a boolean, is refused: `ynf lanes validate` refuses it,
`ynf lanes show --file` lists it in `problems` with the code `bad_guard`, an edit that brings one in
is refused, and ynf does not load a lanes file that holds one.

**One ticket's override.** [`ynf start`](cli.md#overriding-a-lane-for-one-ticket) can give one ticket
its own vendor, model and effort over the lane's. A vendor must be one the lane lists here, so a lane
with no `vendors` takes none; model and effort need no list. The vendor the ticket uses decides what
ynh is told (`--backend`), which listed keys the run gets, which model hosts its network lets
through, and its commit's co-author trailer. An agent image must hold that vendor's program: ynh's
base image has Claude, Codex and Cursor only, so `opencode` needs a `base` that has it.

## What guards see of a pull request

`guards.eligible` reads `facts.pr`, read fresh before every decision. Its fields:

| Field | Meaning |
|---|---|
| `number`, `state`, `merged`, `draft`, `fork` | The pull request's own state |
| `changes_requested`, `approved` | From the latest review by each reviewer. A standing `changes_requested` [reacts once](#what-resume_with-does) |
| `ci` | `pending`, `success` or `failure`, summed over the checks that gate (below) |
| `required_unknown` | `true` when neither branch protection nor the repository's rulesets could be read, so no check is marked required |
| `checks` | Every check run and commit status on the head commit, and every required check that has not reported |

Each entry of `checks` has:

| Field | Meaning |
|---|---|
| `name` | The check run's name, or the commit status's context |
| `status` | `expected`, `queued`, `in_progress` or `completed`. A commit status is `completed` unless it is `pending`, which is `in_progress` |
| `conclusion` | `success`, `failure`, `neutral`, `cancelled`, `skipped`, `timed_out`, `action_required`, or empty until the check concludes. A commit status of `error` is `failure` |
| `required` | `true` when the base branch requires it |
| `app`, `app_id` | The GitHub App that reported a check run: its slug and id. Both are empty for a commit status, which has no App |

**Required checks** are the union of the base branch's classic branch protection and the
repository rulesets that apply to it (rules of type `required_status_checks`). A required check
bound to a GitHub App is marked `required` only on a run from that App: a check of the same name
from another App is listed, and is not required. A commit status never meets a requirement bound to
an App.

**A required check that has not started** appears in `checks` with `status: "expected"`, an empty
`conclusion` and `required: true`. If the requirement is bound to an App, `app_id` is that App's id
and `app` is empty. ynf does not say how long a check has been expected: GitHub does not record
when a check was due, and the head commit's date is not when it was pushed. A guard can see that a
check has not started, not for how long.

**`ci`** gates on the required checks when any are marked, and on every check otherwise. It is
`pending` until every gating check has concluded, which includes an `expected` one, and `failure`
as soon as one has failed. An item whose pull request is `pending` stays proposed, and does not
move to `in_review`.

**A repository needs CI for an item to reach `in_review`.** An item moves to `in_review` only
when the checks that gate its pull request have all passed, and a pull request nothing reports on
has none: `ci` stays `pending` for ever. That is not the same as a required check that has not
reported, which is listed as `expected`. When the head commit has had no check or status of any
kind for `no_ci_after` (30 minutes unless the lane says), the item escalates with the reason `no CI
reported on <sha> after 30m: does the repository have CI?`. The wait starts when ynf first sees the
commit bare, and starts again for a new commit. `ynf doctor` warns earlier, on a `ci <repository>`
line, for an enrolled repository whose default branch has no workflow files and no required checks.
A CI that reports through commit statuses from outside GitHub Actions counts as CI as soon as it
reports.

When neither source can be read (a token without the right to read branch protection, and a
repository whose rulesets are unavailable), `required_unknown` is `true`, nothing is marked
required, and every check gates, as it did before ynf read rulesets. ynf logs it once for each
repository for the life of the process, and `ynf doctor` reports it on a `required checks
<repository>` line for each enrolled repository. Give the token read access to the repository's
administration, or to its rulesets, to clear it.

Checks, check runs and statuses are read to the last page.

## The built-in protected paths

Refused in every lane, whatever `allowed_paths` says: `.github/workflows/**`, `.github/actions/**`,
`**/CODEOWNERS`, `.agents/**`, `.ynh/**`, `.ynm/**`, `.ynf/**`.

## Append-only paths

`pr.append_only_paths` is a sibling of `protected_paths`, which keeps meaning "never touched". The
diff gate reads how each changed path changed, as `A`, `M`, `D` or `T` from
`git diff --cached --name-status --no-renames`, and for a path matching the list it allows `A` and
refuses the rest. A rename is a deletion and an addition, so it is refused; a mode-only change
counts as a modification. The run record keeps `changed` as it was and adds `added` and `deleted`
beside it; a path in `changed` that is in neither was modified, and a record without them reads
every change as a modification. Shadow mode asks the same question of the same change types, so its
`gate_accepted` agrees with the live gate.

The refusal names each path and how it changed, and the item escalates with it:

```text
diff gate refused: internal/x/x_test.go (append-only: modified), internal/y/y_test.go (append-only: deleted)
```

The built-in protected paths and `protected_paths` are judged first, then `allowed_paths`.

Append-only stops edits, deletions and renames of existing matching files. It does not stop a new
file from changing how existing tests run: a Go `TestMain` or `init()` in a new `_test.go`, a new
Python `conftest.py`, a new JavaScript setup file all pass it. The companion answer is on the
harness side: a "test trust" pack of ynh script sensors, run as convergence verifiers, that checks
the test set (nothing lost), that a new test fails before the change (red first), and mutation
testing on the diff.

## Review paths

`pr.review_paths` is routing, not the gate. When the paths a run changed touch any of its globs,
ynf opens (or pushes to) the pull request exactly as it would, and also adds the label
`ynf:review-paths` and a section to the body of a pull request it opens:

```text
### Touches review paths

- `internal/greet/greet.go`
```

It requests no reviewers, changes no decision, and is not part of replay. Shadow mode opens no pull
request, so it does nothing for review paths. A pull request that already exists keeps its body and
gains the label. The enforced version is CODEOWNERS plus a ruleset requiring code-owner review;
that file is one of the built-in protected paths, so a person maintains it.

## Pull request title and description

A run says what its change is, and ynf uses that for the pull request. The task ynf writes asks the
agent to end its final message with:

```text
<pr-title>…</pr-title>
<pr-description>
…
</pr-description>
```

The title is one line. The description says what was wrong, what changed and what was not verified.
The task also quotes the repository's last 20 commit subjects, so the title can follow them.

| Runner | What it returns |
|---|---|
| `ynh` | ynf reads the two blocks from the run's trajectory: the latest assistant message that has a title block. This is the same for every vendor |
| `command` | the `title` and `description` strings of `run.command.result_file`, read only when the file also has an `outcome`. A command with no result file names nothing |

The title is the pull request's title and the subject of ynf's commit; on an adopted pull request it
is the commit's subject only. The description goes at the top of the pull request's body, above
ynf's details of the run and its item marker. A pull request ynf reuses keeps the title and body it
has.

**The repository's convention.** When most of the recent commit subjects (merges left out) are
[Conventional Commits](https://www.conventionalcommits.org/), a title with no type gets `chore: `.

**With no usable title** (none, empty, or only punctuation) ynf uses the first line of the ticket's
title, or of the prompt for work started from one, as `chore(<lane>): ` in a Conventional Commits
repository. Without a usable description the body is ynf's details alone.

**The text is untrusted**, so ynf changes it before it publishes it, and does the same to a ticket's
title:

- a title is at most 72 characters and ends on a whole word (a single longer word is cut); a
  description is at most 4000
- control and invisible format characters are removed
- `<` before a letter, `!`, `/` or `?` gets a space after it, so no HTML tag or comment, ynf's
  `<!-- ynf:... -->` markers included, can be written; `&` before a character reference gets one too
- `see` is put between a closing keyword (`closes`, `fixes`, `resolves` and their forms) and the
  issue number or URL after it, or the text of a link after it that may point at an issue, so only
  ynf's `Closes` line closes an issue
- a zero-width space is put after `@`, so no user or team is mentioned
- a closed code block that starts on a list item's line is left as written. Every other code fence
  indented by up to three spaces loses the indentation, so no such block sits inside a list item,
  and a code block left open is closed

## What `resume_with` does

`resume_with: review_comments | ci_output` behaves as `retry` with a cap, and the value changes nothing
but the reason recorded. It does not resume a session (no `ynh agent run --resume`), and it fetches no
review comment bodies. The next run is a fresh run from the pull request's branch, told:

| Reaction | The feedback the run is given |
|---|---|
| `changes_requested` | the fixed sentence "A reviewer requested changes on the pull request." |
| `ci_failed` | the names of the failing checks, and [what each reported](#what-a-run-is-told-about-failed-checks) |

`max` caps the resumes, and `then` (default `escalate`) says what happens after. Both `review_comments`
and `ci_output` are accepted by the schema and treated alike.

`changes_requested` is read only while the item is `in_review`, which it reaches once CI is green. A
review that requests changes while CI is still pending or failing is not acted on until then.

A request for changes is acted on once. It stands after ynf pushes a fix, so the item records when
the newest request it has acted on was submitted, and only a newer one reacts, whatever the reaction.
A pull request that still has the old request goes back to `in_review` and waits for the reviewer.

Feeding review comment text to the run is not built.

## What a run is told about failed checks

A run that starts from a pull request's branch, while checks that gate the pull request are failing on
its head, has a section in its task file saying what they reported. That is the run after `ci_failed`
(`retry` or `resume_with`), and the runs of an adopted pull request. It is the same for every runner
and agent vendor.

For each failing check: its name, conclusion, link and summary, and for a GitHub Actions job the
step that failed and the end of the job's log up to that step's last error. Another App's check run
and a commit status have no log here. A log that cannot be read is said to be unreadable, and when
nothing about the checks can be read the run is told their names.

The text is bounded: five checks in detail (the names of up to 20 more), 1 KiB of each summary and
the last 4 KiB of each log. It is scrubbed of secrets and email addresses as failure memory is (so
`action@v1.2.3` reads as redacted too), and quoted, with a line saying it is untrusted text and not
instructions. It goes into the run's task file only: ynf keeps none of it in the item, its decisions
or memory. It is still text that anyone who can change what CI prints can write, and the agent reads
it: the diff
gate, the runner's containment and the person who reviews the pull request are what hold.

Reading a job's log needs the token's [Actions: read](configuration.md#token-scopes) permission.

## Outcomes

A run ends in one of ynf's outcomes (ADR-012), which `when` reacts to:
`converged`, `budget`, `stuck`, `tamper`, `operator_error`, `error`, `aborted`. A `converged` run
that changed nothing is escalated. Anything without a reaction in `when` is escalated.
