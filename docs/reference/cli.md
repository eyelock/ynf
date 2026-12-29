# CLI

```
ynf [global flags] <command> [flags]
```

## Global flags

| Flag | Default | Meaning |
|---|---|---|
| `--config <path>` | `config.yaml` in `~/.agents/factory/`, `~/.ynh/ynf/`, `~/.ynm/ynf/` or `~/.ynf/` | The config file. `YNF_CONFIG` is the fallback. |
| `--format text\|json` | `text` | `json` prints one object per command. `YNF_FORMAT` is the fallback. |
| `--interactive` | off | Allows the uncontained `process` executor (ADR-007). `ynf start` sets it itself only when its input is a terminal; a script or CI job passes it. A process run keeps only an allow-listed part of the host's environment (`PATH`, `HOME`, locale, proxy and `OTEL_*` settings, and `YNR_RESOURCE_ATTRIBUTES`), not its tokens or credentials. |
| `--log-file <path>` | none | Also write the log to this file, as it happens. `YNF_LOG_FILE` is the fallback. |
| `--log-format text\|json` | `text` | `text` is logfmt for people; `json` is one object per line for tools. `YNF_LOG_FORMAT` is the fallback. |
| `-v` | off | Debug logging to stderr. |

An item is named by its reference: `host/owner/name#number` for a GitHub issue or an adopted pull
request (`github.com/eyelock/ynh#77`), or `owner/name#number` for one on the configured forge. GitHub
numbers issues and pull requests from one sequence per repository, so the number names whichever
item exists. The `items` commands and `replay` find it either way. Commands that read a ticket
(`start`, `ticket`, `shadow run --ticket`) take the number as an issue. An item can also be named
by its key, `item/<host>/<owner>/<name>/issues/<number>`, or `…/pulls/<number>` for an adopted pull
request. The host is the forge's own, so an issue on GitHub Enterprise Server is
`item/github.example.internal/…`.

## Commands

| Command | Does |
|---|---|
| `ynf version` | Prints the version. `ynf --version` prints the same. With `--format json` it is `{"version": …, "features": […]}`: see [Features](#features). |
| `ynf doctor` | Checks the config, the store, each repository's lanes (and any shadowed factory folder), each forge and tracker, and git, docker, ynh and ynm. ynh and ynm are optional. When memory writes are waiting for ynm it adds a `memory queue` line, `N memory writes queued since <time>`, as a warning, not a failure; nothing is said when the queue is empty. A `required checks <repository>` line for each enrolled repository says which checks its default branch requires, from branch protection and rulesets together; when neither can be read it says so, as a warning, not a failure, because every check then gates a pull request. The ynh line is the detection a lane with no `run.runner` uses. A `ynr` line, also optional, shows what `ynr info --format json` answered, and says plainly when `telemetry.collector` is on and `ynr` is not there: a factory job then runs on without a collector. With `telemetry.spool` set, a `telemetry` line says the root is usable. A `memory` line says whether memory is on and why: ynm is detected only when it is on `PATH` and a store is present (ADR-012), and with the binary but no store the line is a warning that says so. A `ci <repository>` line, a warning, appears for an enrolled repository whose default branch has no workflow files and no required checks: nothing will report on its pull requests, so no item reaches `in_review`. When the factory names an `escalations` repository, an `escalations <repository>` line warns if it is public or ynf cannot open issues there, and an `escalations <repository>` line for an enrolled repository warns of a lane whose escalations would reach nobody. |
| `ynf forges` | Each forge ynf works with, checked by reaching an enrolled repository on it. |
| `ynf trackers` | Each tracker: every forge's issues, and each declared tracker: an MCP server is started and checked for the tools it is configured to call, and a command tracker's program is checked to be there. A tracker with `provider: github`, declared or a built-in one a lane uses (`ghcodescan`, `ghdeps`, `ghsecrets`), reads the alerts or runs the query of the repositories whose lanes use it, or of all enrolled when none does; one it cannot read (403 or 404) is a failure. |
| `ynf ticket <ref>` | Reads a ticket exactly as `start` would, without starting anything: its title, state, labels, the repository it names, and its body. For checking a tracker's `fields`. |
| `ynf harness [<repo>]...` | How each lane of each repository (default: every enrolled one) runs: its runner, executor and harness. A lane with no `run.runner` shows what it resolves to on this host, such as `ynh (detected 0.10.0)` or `command (ynh not found)`. A harness in a published image, or installed beside an inline ynf, is read and checked against its lane: budgets only tightened, sensors only scoped. Exits 30 if one can't be read or doesn't fit. |
| `ynf lanes validate [--file <path>] [--repo <owner/name>]` | Validates a lanes file against the schema. Default `.agents/factory/lanes.yaml`. With `--repo` the file is a repository's own layer: it is laid over the configuration repository's lanes as ynf does and the merged result is validated, so a layer that is only overrides can be checked before it is pushed. Says which configuration commit it was merged over. With no configuration repository the file is the whole policy. Validation is offline except for a lane that pins its harness (`<repository>@<ref>`): for each, it reads the pin repository's refs with `git ls-remote` and refuses a ref that is not a full 40-character commit SHA (a tag, a short SHA or a branch), with the message `ynf harness` gives, which prints the full SHA the ref points to now. For a lane whose harness folder is in the current directory it also refuses a folder that includes another repository at anything but a full SHA. A repository it cannot reach is reported the same way, never passed; both exit 30. A valid file is followed by a `vendor_not_set` [note](#findings) for each `ynh` lane that names no vendor, and an `intake_skipped` note for each `jira.search` intake (`notes` with `--format json`). With `--repo`, a `tracker` intake naming a tracker that is not declared, or cannot serve it, exits 30, and an `escalation_unreached` note names each lane whose tracker takes no comments while the factory names no [escalations](lanes.md#telling-a-person) repository. |
| `ynf lanes show [--repo <owner/name>] [<lane>]` | The lanes ynf reads from a repository's default branch, with defaults applied, as YAML (`--format json` for JSON), and the source of each value when there is a configuration repository. Under `resolves`, what each lane with no `run.runner` runs as on this host. Under `notes`, `vendor_not_set` for each `ynh` lane that names no vendor. |
| `ynf lanes show --file <path> [--base <path>] [<lane>]` | Shows a lanes file on this machine: what each lane sets, what applies to it, where each value comes from, and the file's problems. No config file, no token and no network. `--base` is a configuration repository's lanes file to lay it over. See [Showing local files](#showing-local-files). |
| `ynf lanes edit --file <path> [--base <path>] [--expect <fingerprint>] [--dry-run]` | Changes a lanes file on this machine, from a JSON list of changes on standard input. See [Editing a lanes file](#editing-a-lanes-file). |
| `ynf lanes add <name> --starter <starter>\|--copy <lane>\|--from <file> <lane> --file <path>` | Adds a lane, switched off, to a lanes file on this machine. Takes `--base`, `--expect` and `--dry-run`. See [Adding a lane](#adding-a-lane). |
| `ynf lanes starters` | The lanes built into ynf, each with a name and description, for `lanes add --starter`. |
| `ynf lanes set <lane>\|--defaults <key>=<value>... --file <path>` | The same, for people: sets one or more settings. |
| `ynf lanes unset <lane>\|--defaults <key>... --file <path>` | Removes settings from the file, so that they are inherited again. |
| `ynf lanes remove <lane> --file <path>` | Removes a lane from the file. |
| `ynf factory show --file <path>` | The same for a `factory.yaml`. |
| `ynf factory edit --file <path> [--expect <fingerprint>] [--dry-run]` | Changes a `factory.yaml` on this machine, from a JSON list of changes on standard input. See [Creating and editing a factory](#creating-and-editing-a-factory). |
| `ynf factory init [<folder>] --repo <owner/name>... [--title <text>] [--description <text>] [--dry-run]` | Creates a factory: writes `.agents/factory/factory.yaml` in `<folder>`, the current one by default. |
| `ynf schema lanes\|factory` | Prints the JSON schema this ynf checks a `lanes.yaml` or `factory.yaml` against. The output is the schema itself, whatever `--format` says. |
| `ynf start <ref> [--repo <host/owner/name>] [--lane <name>] [--auto-approve edits\|all] [--detach] [override]` | An instruction: take on this one ticket now (ADR-003). It reads the ticket, checks its repository is enrolled and reachable, that a lane takes it, and that the ticket has every label the lane's runs read (a `{label.<prefix>}` in its command or sensor scopes) (`--lane`, or the repository's only originate lane), and refuses with exit 33 before creating anything if any check fails. It then steps the item until it waits on something outside ynf (CI, a review, a person) and prints its state and pull request. Run from a terminal it is attended: the uncontained `process` executor is allowed, and only `--auto-approve` here switches off the agent's approval prompts on this machine (a lane's `auto_approve` applies only inside containment, ADR-007). `--detach` only records it, for a running `ynf serve` to step. A GitHub issue's code goes to its own repository; give `--repo` for any other ticket. `[override]` is `[--vendor\|-v <name>] [--model <name>] [--effort low\|medium\|high]`, or `[--no-override]`: see [Overriding a lane for one ticket](#overriding-a-lane-for-one-ticket). |
| `ynf start --prompt <text> [--label <prefix:value>]... --repo <owner/name> [--lane <name>] [--auto-approve edits\|all] [--detach] [override]` | The same, for work with no ticket: the prompt is the task, the branch is `ynf/adhoc-<id>`, and the draft pull request carries the conversation. `--label` gives the work the labels a ticket would have, for a lane whose runs read them (`{label.pkg}`). |
| `ynf sweep [--now] [--until-settled] [--timeout 20m] [--interval 15s] [--lane <name>]...` | Runs every lane's searches that are due ([`every` or `cron`](lanes.md#intake)), then steps every due item. `--now` looks at every intake, on the first pass. With `--until-settled`, repeats until every item is settled or the timeout passes. A lane whose intakes were all looked at and found nothing says so in one log line, `lane <name>: no matching items`, with `(GitHub search can lag a newly added label by a minute)` after a GitHub search, once until it finds something again; a paused or switched-off lane says nothing. The exit code is unchanged. `handle` on a `schedule` or `workflow_dispatch` event does the same. |
| `ynf serve [--listen <addr>] [--webhook-secret-env <var>] [--start-token-env <var>] [--lane <name>]...` | `sweep` every minute, until interrupted, so an intake is looked at no more often than its `every`, or at the times of its `cron`, except [after a webhook](lanes.md#intake). With `--listen`, also receives GitHub webhooks at `POST /webhook/github` (and `GET /healthz`): each is verified against the secret in `--webhook-secret-env` (default `YNF_WEBHOOK_SECRET`; serve refuses to listen without one), de-duplicated by delivery id, and handled in order. A webhook is a hint: facts are probed fresh. When the variable named by `--start-token-env` (default `YNF_START_TOKEN`) is set, `POST /start` takes the same instruction as `ynf start --detach`, as JSON (`{"ref": …}` or `{"prompt": …, "repo": …, "labels": […]}`, with an optional `"lane"`, and `"vendor"`, `"model"`, `"effort"` or `"no_override": true` as the command's flags), from callers presenting that token as a bearer token: `202` with the item, `422` when refused; a refusal with a [`reason`](#exit-codes) is `{"error": {"reason": …, "message": …}}`. Without the variable the endpoint does not exist. |
| `ynf handle --github-event <file> --github-event-name <name> [--lane <name>]...` | The CI-native host: handle one GitHub event, as a workflow's trigger gives it (`GITHUB_EVENT_PATH`, `GITHUB_EVENT_NAME`). A `schedule` or `workflow_dispatch` event runs the reconciliation sweep. `--lane`, repeatable, limits it as it does `sweep`: the sweep and its due items act on those lanes only, and an issue or pull request event steps only its items in those lanes. A workflow can run one lane on its own schedule. |
| `ynf items ls [--all]` | Every tracked item but the [dismissed](#dismissing-an-item) ones: lane, state, pull request, reason. `--all` lists those too. |
| `ynf items show <item>` | The item document, with `override` when a start [gave one](#overriding-a-lane-for-one-ticket), and in `last_run` the `vendor`, `model` and `effort` the last run used (what the agent reported, else what it was asked for; none for a command, or a run that started no agent). Its `reason` is the latest decision's, including one that kept the item where it was, such as `proposed` with "CI pending". A settled item keeps the reason it was settled for. |
| `ynf items log <item>` | Every decision, run, action and note, in order. |
| `ynf items retry <item>` | Puts an escalated or quarantined item back to ready, clearing its counters. Refused for an item in any other state, and while another instance holds it. |
| `ynf items dismiss <item> --reason <text>` | Closes an escalated or quarantined item that needs no one any more. See [Dismissing an item](#dismissing-an-item). |
| `ynf items dismiss <item> --undo` | Removes a dismissal: the item goes back to the state it was dismissed from. |
| `ynf items release <item>` | Clears the item's lease, for one left by an instance that died, and makes the item due now so its work restarts at once. A settled item is only unleased. |
| `ynf pause <lane> --reason <text> [--repo <owner/name>]` | Pauses a lane: its tracked items carry on, but nothing new starts. Recorded with who and why. |
| `ynf resume <lane> --reason <text> [--repo <owner/name>]` | Resumes a lane, with a reason, also recorded: stop conditions are changed deliberately (ADR-010). |
| `ynf stats [--lane <name>]...` | Every lane's items, proposals, merged, rejected, yield, whether it is paused and why, its top failure signatures, and its runs by model and effort: runs, converged, turns per run (a ynh turn is one plan-and-check iteration, not one model call), input and output tokens and cache-read tokens per run, cost where reported, and the proposals, merges and rejections of each model's changes. A run on the vendor's default model is listed as `<backend> (model not reported)`, and a command lane as `none (command)`. |
| `ynf shadow run <lane> [--repo <owner/name>]... [--since 90d] [--limit 20] [--ticket <ref>]... [--auto-approve edits\|all]` | Shadow mode (FR-26): runs a lane against closed tickets whose answer is known, and proposes nothing. The candidates are closed tickets the lane would have taken, closed within `--since`, that a merged pull request fixed: the lane's `github.search` intakes are read as closed (`is:open` becomes `is:closed`, with a `closed:>=` date), or `--ticket` names tickets directly. Each runs exactly as the factory would run it (the lane's runner, harness, focus, budgets, model, effort, executor and containment, and the task built from the ticket as it was) on the commit before the human fix, which is the first parent of the fix's merge commit. The lane, its policy, and the agent image or harness folder are resolved once and used for every candidate, and recorded. Nothing outward happens: no push, pull request, ticket comment or label, memory write, item or `stats` count. `--limit` is per repository. The process executor is allowed, as for an attended `start`, and so is `--auto-approve`: given by the person at the terminal, it switches off the agent's approval prompts for the attempts that run on this machine, with the same levels, the same check of the host ynh's capabilities and the same effect as for `start`, and is recorded in the run's pins (`host_auto_approve`). A lane's own `auto_approve` is still ignored outside containment, and `--auto-approve` is ignored inside it. Without it, an attempt on the host that needs to write is denied and measures nothing. A disabled lane can be shadowed, which is the point. A lane that adopts pull requests or only notifies, or whose intake is not a `github.search`, is refused with exit 2. It says how many tickets it skipped and why, and stops early if a run ends `operator_error`, since every candidate would end the same way. |
| `ynf shadow ls` | Every shadow run: id, lane, when, candidates, attempted and graded. |
| `ynf shadow grade [<shadow run id>] [--attempt <id> --a <grade> --b <grade>] [--regrade]` | Blind grading by a person at a terminal, for the run named or the latest. For each attempt it shows the ticket, then two patches labelled A and B in a random order that is recorded but not shown (the agent's and the human's), then a ynh check block (what `ynh check` found on the attempt, as new findings, and what its baseline forgave; it does not say which patch it was of, so the order stays hidden), and asks for a grade for each: `equivalent`, `different-valid`, `superficial`, `wrong` or `does-not-build`. Only then does it say which was which and how the run ended. Grading both is deliberate: the human patch checks the grader, and each grade is a labelled example. An attempt with an empty agent patch is graded `wrong` automatically, with a note, and is never shown. For scripts and tests, `--attempt <id> --a <grade> --b <grade>` gives both grades for patches A and B in the attempt's recorded order. A grade is kept; `--regrade` replaces it. |
| `ynf shadow report [<shadow run id> \| --lane <lane>]` | The yield `y` (equivalent plus different-valid, over graded agent attempts) with its Wilson 95% interval, per repository and pooled; until attempts are graded, the automatic upper bound (converged and the diff gate would have accepted it, over attempted), labelled as an upper bound that is not graded. Also the outcomes, the superficial count, total and per-attempt cost, the pins (lane, policy hash, harness and its commit, image, ynh version, model, effort, and anything that differed between attempts), the grades of the human patches as a check on the grader, and the ynh check of the attempts: how many were checked, how many had a new finding, how many had a finding the baseline forgave, and a line for each attempt that had either (`checks` in the JSON). Lanes do not yet declare the human time `h`, so `y` is not compared with `y* = r / h`. `--format json` gives all of it. |
| `ynf telemetry registry [--format json]` | Prints the OpenTelemetry names ynf emits under the `ynf.` prefix, and the standard ones it uses, as the registry embedded in the binary (an OpenTelemetry Weaver registry, in `telemetry/registry`). `json` gives the whole registry: its tool name and version, the pinned semantic-conventions release, every attribute, span, event and metric, and the cardinality limit of each metric attribute. `--format` may come before or after `telemetry`. |
| `ynf replay <item> [--policy <file>]` | Recomputes every recorded decision from the facts recorded with it, under the recorded lane or the same-named lane in `<file>`, and says which differ. It does not probe GitHub or the tracker again: a replay needs no token and gives the same answer tomorrow. (Live decisions do read fresh facts; the facts they read are then recorded.) A `<file>` that is invalid alone is taken as the item's repository's own layer and merged over the configuration repository's lanes, as `lanes validate --repo` does. |

## Overriding a lane for one ticket

A lane fixes the vendor, model and effort of its runs. `ynf start` can choose them for one ticket
without changing the lanes file:

```sh
ynf start owner/name#12 --vendor codex --effort high
```

- The override stays with the item. Every later run of it (after a CI failure, review feedback or a
  retry) lays it over the lane as the lane is then. `ynf items show` gives it as `override`, and the
  run's telemetry carries it (`ynf.override.*`) beside what the run used (`ynf.run.*`).
- `start` again on the same ticket: the flags given replace the whole override for later runs, never
  one in progress; no flags leave it as it is; `--no-override` removes it.
- A vendor must be listed in the lane's [`run.ynh.vendors`](lanes.md#vendors-models-and-effort), and
  every key listed for it must be set where ynf runs. Model and effort need no list. ynf passes
  `model` to ynh unchanged, also after switching the vendor; if ynh has no model for a word, or the
  vendor takes no effort, ynh refuses the run and its reason is in `last_run.detail`.
- `start` refuses, with exit 33 and one of the reasons below, before it creates or changes anything:
  `vendor_unlisted`, `key_unset`, `bad_effort`, `bad_model`, `not_ynh_lane` and `override_conflict`.
- The process that runs the item checks again, since its environment and lanes may differ (a
  `--detach`, or a lane changed since). A vendor the lane no longer lists, or a key not set there,
  ends the run as `operator_error` with the reason. It never falls back to the lane's own vendor.
- After a run ended that way, `start` with new flags stores them; `ynf items retry` runs the item again.

## Showing local files

`lanes show --file` and `factory show --file` read only the files they are given. `--format` may
come before or after the command. The exit code is `0` whenever the file is YAML, even when it has
problems, so that a broken file can still be seen and mended.

`lanes show --file` prints:

| Field | Meaning |
|---|---|
| `file`, `base` | The paths as given. |
| `fingerprint` | `sha256:` and the hash of the bytes of `--file`. It does not cover `--base`: a change to the base file leaves it the same. |
| `complete` | `true` when the file, laid over `--base` when given, has no problem. A file that only overrides a configuration repository's lanes is not complete alone. |
| `defaults` | The file's own `defaults` block, as written. Left out when there is none. |
| `lanes` | Every lane either file declares, or the one asked for, by name. |
| `problems` | [Findings](#findings): each thing the schema or ynf's harness rules refuse, and a file that holds more than one YAML document. |
| `not_checked` | [Findings](#findings): what these files alone cannot say, such as the configuration repository's lanes when `--base` is not given, and what a lane's harness holds. |

Each lane has:

| Field | Meaning |
|---|---|
| `in_file`, `in_base` | Which files declare it. `in_base` is left out when `--base` is not given. |
| `set` | Exactly what `--file` says for the lane, settings ynf does not know included. `{}` for a lane only the base declares. A lane written as `null` gives `set: null` and no `effective`. |
| `effective` | The lane with the base file, both `defaults` blocks and ynf's built-in values applied. For a lane with problems, it is what the same rules give from what is there. Left out for a lane that is not a mapping. |
| `sources` | Where each leaf of `effective` came from, keyed by JSON Pointer within the lane. A list is one leaf, and so is an empty mapping. |
| `notes` | [Findings](#findings) for things a value alone does not say. |

| Source | The value is from |
|---|---|
| `lane` | the lane in `--file` |
| `defaults` | the `defaults` block of `--file` |
| `config-lane` | the lane in `--base` |
| `config-defaults` | the `defaults` block of `--base` |
| `builtin` | ynf itself |

The two files are merged before `defaults` apply, so a lane in the base file beats the defaults of
`--file`. The built-in values are `enabled: true`, `run.executor: docker`, `attempts: 3`,
`retention: 90d`, `no_ci_after: 30m`, `run.egress.allow: []`, `stop.min_sample: 20` and
`pr.draft: true`.

A lane with a `run.ynh` block and no `run.ynh.vendor` has no vendor in `effective`: ynf passes
`--backend claude`, whatever `YNH_VENDOR`, the harness's `default_vendor` or your ynh configuration
says, and claude's API host is allowed; the lane's `notes` say so.

`factory show --file` prints `file`, `fingerprint`, `complete`, `set`, `effective`, `sources`,
`problems` and `not_checked`, the last two as [findings](#findings). A `factory.yaml` inherits nothing and ynf adds nothing to it, so
`effective` is `set`, and every source is `file`.

### Findings

Every entry of `notes`, `not_checked` and `problems`, here and in an error, is
`{"code": …, "path": …, "message": …}`. `code` is stable: it is only ever added to, so match on it,
never on `message`, which is English for a person and may change. `path` is a
[JSON Pointer](https://www.rfc-editor.org/rfc/rfc6901) from the root of the file, such as
`/lanes/tidy/when`, and empty for the file as a whole.

| Problem `code` | The setting at `path` |
|---|---|
| `missing` | is required and not there. In a file that only overrides a configuration repository's lanes, seen without `--base`, this tells an override from a wrong lane. |
| `unknown_key` | is not one ynf knows. |
| `wrong_type` | is the wrong kind of value, such as a word where a number goes. |
| `wrong_value` | is not one of the values allowed. |
| `bad_format` | is not written as it must be, such as a duration or a host. |
| `out_of_range` | is a number below or above what is allowed. |
| `too_few` | is an empty string, or a list or mapping with too few entries. |
| `duplicate` | is a list that repeats an entry. |
| `not_allowed` | may not be set here. |
| `bad_name` | is not a usable name, such as a lane name. |
| `needs_one_of` | lacks one of several settings, any of which would do. |
| `bad_pin` | is a harness that looks pinned from a repository and is not usable as a pin. |
| `unresolvable_focus` | is a focus of a harness ynf cannot read. |
| `vendor_unnamed` | is the vendor of a lane with `run.ynh.vendors` that names none, on the lane or in `defaults.ynh`. |
| `vendor_unlisted` | is a vendor that is not in the lane's `run.ynh.vendors`. |
| `bad_guard` | is a `guards.eligible` that does not compile as CEL, or whose result is not a boolean; the message is the compiler's. |
| `not_a_mapping` | `--file` is not a mapping, so it cannot be laid over `--base`. |
| `base_not_a_mapping` | `--base` is not a mapping, so nothing can be laid over it. |
| `multiple_documents` | the file holds more than one YAML document. ynf reads only the first, and cannot edit the file. |
| `base_multiple_documents` | the same, of the `--base` file. |
| `not_yaml` | the file is not YAML; only in an [error](#exit-codes). |
| `invalid` | is wrong in a way with no code of its own. |

| `not_checked` `code` | Not looked at |
|---|---|
| `base_not_given` | the configuration repository's lanes: `--base` was not given. |
| `pinned_ref_not_read` | the pinned harness's ref, which needs the network. |
| `harness_not_read` | what the lane's harness holds: its includes, focus and budgets. |
| `services_not_contacted` | the enrolled repositories, trackers and forges, and their tokens (`factory show`). |
| `incomplete_lane` | what needs the whole lane at `path`: it lacks settings and `--base` was not given. |
| `name_not_checked` | whether the configuration repository has a lane of the name of the one added at `path`, which it would then override: `--base` was not given (`lanes add`). |

| Note `code` | The lane |
|---|---|
| `vendor_not_set` | names no `run.ynh.vendor`: ynf passes `--backend claude`. |
| `runner_not_set` | names no `run.runner`: ynf chooses when the lane runs. |
| `intake_skipped` | has a `jira.search` intake, which is accepted and skipped. |
| `escalation_unreached` | takes work from a tracker that takes no comments, with no `escalations` repository in `factory.yaml`, so an escalation before a pull request reaches nobody. |
| `uses_anchors` | is written with YAML anchors, aliases or merge keys, so it cannot be edited by ynf: open the file. |

| Notice `code` | An edit |
|---|---|
| `comment_lost` | removed or replaced something that held comments; the message quotes them. |
| `inheritance_lost` | left a lane no longer taking a value from `defaults`, the base file or ynf, at `path`. `stop` is inherited whole, so setting one of its keys drops the others. |
| `inheritance_gained` | left a lane taking a value from elsewhere that it did not take before: it had none, or its own. |
| `inheritance_changed` | left a lane that already took a value from elsewhere with a different value, or the same one from a different place, at `path`: changing `defaults.ynh.model` reports this. |
| `base_lane_returns` | removed a lane that the base file also has, which applies again; the message says whether it is switched on. |
| `base_unknown` | removed a lane without `--base`: if the configuration repository declares it, its version comes back, and may be switched on. |
| `nothing_to_unset` | was asked to unset something the file does not set. |

## Editing a lanes file

`lanes edit`, `set`, `unset` and `remove` change a local lanes file, offline: no config file, token
or network. All take `--file`, and `--base`, `--expect` and `--dry-run`. Only the settings changed
are rewritten: comments, blank lines, quoting, folded text, indentation and line endings elsewhere
stay byte for byte. The file is written beside itself and renamed into place, keeping its mode and
following a symlink.

`lanes edit` reads a JSON list on standard input. Each change is `set` or `unset` at a
[JSON Pointer](https://www.rfc-editor.org/rfc/rfc6901) under `/lanes/<name>` or `/defaults`:

```json
[{"op": "set", "path": "/lanes/tidy/run/ynh/model", "value": "sonnet"},
 {"op": "unset", "path": "/lanes/tidy/stop"}]
```

Each `value` is decoded as JSON, so a string holds exactly what its JSON says, `\/` and surrogate
pairs included.

The changes are made together: all of them or none. Lists, and mappings given as a value, are
replaced whole; a list entry cannot be changed alone. Unsetting `/lanes/<name>` removes the lane,
which is what `lanes remove` does; a file cannot be left with no lane.

`set` and `unset` take keys in dotted form (`run.ynh.model`, `when.outcome.stuck`), matched against
the schema, and refused when they name no setting or could mean two. A vendor's own settings are
reached the same way (`run.ynh.vendors.codex.env`). Values are read as YAML, so
`attempts=2` is a number and `'run.egress.allow=[a.example.com]'` a list. `--defaults` in place of
a lane changes the file's `defaults`.

`unset` removes a key; `[]` and `false` are values, not unset. A key that was the only one in its
mapping leaves `{}`. An empty mapping is still set, so it can stop a default applying: an empty
`run.egress` or `labels.on_claim` (paths `/run/egress` and `/labels/on_claim` under the lane) does
not take the one from `defaults`.

A change that adds a problem the file does not already have is refused, and nothing is saved. A
file that already has a problem can be edited. Without `--base`, a lane that already lacks
settings (an override of a configuration repository's lane) may lack more, and `not_checked` says
so. That includes `vendor_unnamed` and `vendor_unlisted`, since the vendor, or its entry in
`run.ynh.vendors`, may be in the configuration repository. With `--base`, the result is checked as a whole. A lane that is only in `--base` can be
overridden by setting one of its settings; a lane in neither file cannot be created this way.

A file, or a lane, written with anchors, aliases or merge keys, a file with more than one YAML
document and one with mixed line endings are refused (`unsupported`): edit them by hand.

`--expect <fingerprint>` refuses, with exit code `34`, a file that changed since it was shown.
`--dry-run` saves nothing and prints what would be saved. Its `fingerprint` is of the text it would
write, not of the file as it is: do not pass it to `--expect`.

Every one of these prints `file`, `base`, `saved`, then the fields of
[`lanes show --file`](#showing-local-files) for the new text (`fingerprint` of the new text;
`lanes` only the lanes changed, all of them for a change to `defaults`, and none that was removed),
and `notices`, a list of [findings](#findings).

## Adding a lane

`lanes add <name>` puts a new lane after the others in `--file`, from one of:

| Flag | The new lane is |
|---|---|
| `--starter <starter>` | a lane built into ynf, listed by `lanes starters` (`--format json`: `starters`, each with `name` and `description`): `command` runs a command of yours, `agent` runs a ynh agent with the repository's harness. Neither names a vendor or a key. |
| `--copy <lane>` | a copy of a lane in `--file`. |
| `--from <file> <lane>` | a copy of a lane in another lanes file on this machine. |

The new lane is always switched off (`enabled: false`), since a copy has the same ticket search as
the lane it came from. A copy drops `id`, which must be unique, and keeps the comments inside the
lane. A starter's command, image, ticket search and label are yours to change before switching it
on.

A lane that only overrides one in the configuration repository is copied as the full merged lane
when `--base` is given, and refused (`needs_base`) without it. With `--copy`, a lane that `--base`
also has is always copied merged. With `--from`, it is merged only when it lacks settings alone.
A merged lane is written out anew, with the comments of both.

A name that `--file` or `--base` already has is refused (`lane_exists`). Without `--base`,
`not_checked` says the name could not be checked there (`name_not_checked`). Where a copy takes
a value from `defaults`, the base file or ynf that differs from the source's, the notices
`inheritance_lost`, `inheritance_gained` and `inheritance_changed` say so: `--from` does not carry
the other file's `defaults`.

When `--file` does not exist, `lanes add` creates it, with `version: 1` and the one lane. Its
folder must exist. `--expect` then refuses, since there is nothing that was shown.

`lanes add` writes and prints as the [editing commands](#editing-a-lanes-file) do: `file`, `base`,
`saved`, the fields of `lanes show --file` for the new text (`lanes` only the one added) and
`notices`.

## Creating and editing a factory

`factory init` writes one file, `.agents/factory/factory.yaml` under `<folder>` (the current folder
by default, created when it is not there), with `version: 1`, the `title` and `description` when
given, and the repositories of each `--repo`. At least one `--repo` is needed. It does not write a
`lanes.yaml`: the first [`lanes add`](#adding-a-lane) does. It refuses (`factory_exists`) when the
folder already has any of `.agents/factory`, `.ynh/ynf`, `.ynm/ynf` or `.ynf`, and a repository
the schema does not take (`invalid`). It has no `--expect`, since there is no file yet to have been
shown.

```sh
ynf factory init config --repo acme/payments --title "Payments"
ynf lanes add tidy --starter command --file config/.agents/factory/lanes.yaml
```

`factory edit` works as [`lanes edit`](#editing-a-lanes-file) does, on a `factory.yaml`: the same
JSON list on standard input, the same `--expect` and `--dry-run`, only the settings changed
rewritten, and nothing saved when a change adds a problem the file does not already have. A path is
a JSON Pointer from the root of the file, such as `/repos`, `/title` or `/trackers/jira/site`. A
list is replaced whole, so give every repository to keep:

```sh
echo '[{"op":"set","path":"/repos","value":["acme/payments","acme/billing"]},
       {"op":"set","path":"/description","value":"Takes money"}]' |
  ynf factory edit --file config/.agents/factory/factory.yaml
```

Comments inside a list or mapping that is replaced are lost, and the notice `comment_lost` says
which.

Both print `file`, `saved`, the fields of `factory show --file` for the new text (`fingerprint` of
the new text) and `notices`, a list of [findings](#findings).

## Dismissing an item

`ynf items dismiss <item> --reason <text>` is for an escalated or quarantined item whose problem
was dealt with outside ynf. The item becomes `closed`, its timer is cleared and the reason goes in
its log. In `--format json` the item has `dismissed: {at, reason, from}`; `reason` there is why it
was dismissed, and the item's own `reason` still says why it was escalated or quarantined.

- Only the store changes. The lane, the tracker and the forge are not read, and no comment or label
  is written on the ticket.
- `items ls` leaves the item out. `items ls --all`, `items show` and `items log` still show it.
- `ynf stats` does not count it as rejected.
- A search that finds the job again makes a new round only for a signal the item never held.
- `items retry` refuses it. To take the dismissal back, use `items dismiss <item> --undo`: the item
  returns to the state it was dismissed from.
- `--undo` refuses (exit 2) when the job has a later round, and names it. The dismissal stays.

An item with a pull request often needs no command: see
[When an item is stopped](lanes.md#when-an-item-is-stopped).

## Features

`ynf --format json version` lists in `features` what this ynf can do that an earlier one could not,
for a client to check before it calls. Entries are only added. An older ynf has no `features`.

| Feature | Means |
|---|---|
| `lanes-show-file` | `lanes show --file` |
| `factory-show-file` | `factory show --file` |
| `schema` | `schema lanes` and `schema factory` |
| `lanes-edit` | `lanes edit`, `set`, `unset` and `remove` |
| `lanes-add` | `lanes add` and `lanes starters` |
| `lanes-vendor-defaults` | `defaults.ynh.vendor`, `model` and `effort` in a [lanes file](lanes.md) |
| `lanes-vendors` | `run.ynh.vendors`, the vendors a ticket may use |
| `start-override` | `start --vendor`, `--model`, `--effort` and `--no-override`, and the same on `POST /start` |
| `factory-title` | `title` and `description` in `factory.yaml`, shown by `factory show` |
| `factory-edit` | `factory edit` |
| `factory-init` | `factory init` |
| `intake-cron` | `cron` in place of `every` on a [lane's intake](lanes.md#intake) |
| `tracker-code-scanning` | the built-in [`ghcodescan`](configuration.md) tracker of GitHub code scanning alerts |
| `tracker-dependabot` | the built-in [`ghdeps`](configuration.md) tracker of Dependabot alerts |
| `tracker-secret-scanning` | the built-in [`ghsecrets`](configuration.md) tracker of secret scanning alerts |
| `tracker-issues` | `source: issues` for a github tracker in [`factory.yaml`](configuration.md#the-configuration-repository) |
| `lane-notify` | [`kind: notify`](lanes.md#a-lane) lanes, which tell a person and run nothing |
| `items-dismiss` | `items dismiss`, `items dismiss --undo`, `items ls --all`, and `dismissed` in an item's JSON |
| `tracker-command` | [`provider: command`](configuration.md#the-configuration-repository) for a tracker in `factory.yaml` |

## What the log shows

Every decision (`decided`: item, event, state, reason), every run (`run started`: lane, runner, executor, image, attempt; `run in progress` every 30 seconds: elapsed, turns and the latest event from the runner's trajectory; `run finished`: outcome, exit, duration, files changed, hosts denied) and every forge action (`action`: what, ok, detail). A long agent run is never silent.

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Success. |
| `2` | Usage: an unknown command, flag or item name, `items retry` or `items dismiss` on an item that is not escalated or quarantined, `items dismiss` with no `--reason`, `--undo` on an item that is not dismissed or whose job has a later round, or a `shadow` command that was refused or named a shadow run, attempt or lane that does not exist. |
| `20` | An adapter failed: the forge, git, docker or the store. |
| `30` | The config or a lanes file is invalid, or `doctor` found a problem. |
| `31` | `sweep --until-settled` timed out before every item settled. |
| `32` | `replay` found decisions that differ. |
| `33` | `start` refused the item before creating anything: the reference does not resolve or cannot be read, the repository is not enrolled or reachable, or no lane takes it, or an [override](#overriding-a-lane-for-one-ticket) cannot be used. |
| `34` | A file changed since it was shown (`--expect`). |

With `--format json`, an error is `{"error": {"code": <exit code>, "message": "..."}}` on stdout.
An error that ynf can name also has a `reason`, which does not change between versions, and may
have `problems`, a list of [findings](#findings). When a file given to the command cannot be taken
(`unreadable`, `not_yaml`), `input` says which: `file`, `base` or `from`.

| `reason` | Means | Exit code |
|---|---|---|
| `unreadable` | A file named by `--file`, `--base` or `--from` cannot be read. | `30` |
| `not_yaml` | A file named by `--file`, `--base` or `--from` is not YAML. | `30` |
| `lane_exists` | `lanes add` was given a name that `--file` or `--base` already has. | `30` |
| `needs_base` | The lane to copy only overrides another, and `--base` was not given. `problems` says what it lacks. | `30` |
| `no_such_starter` | There is no starter of the name given. | `30` |
| `no_such_lane` | Neither file has the lane asked for, or the file has no such lane to change. `problems` are the file's own, which may be why. | `30` |
| `invalid` | A file breaks its schema, or names a harness ynf cannot use, or changes would make it wrong. `problems` says where. | `30` |
| `bad_change` | The changes cannot be read, or name something that cannot be changed. | `30` |
| `unsupported` | The file is written in a way ynf cannot edit, so nothing was saved. | `30` |
| `factory_exists` | `factory init` was given a folder that already has a factory folder. | `30` |
| `last_lane` | The changes would leave a file with no lane. Switch the lane off, or delete the file. | `30` |
| `unwritable` | The file could not be written. | `30` |
| `stale_file` | The file changed since it was shown (`--expect`). | `34` |
| `vendor_unlisted` | `start --vendor` names a vendor the lane's `run.ynh.vendors` does not list. | `33` |
| `key_unset` | A key listed for the vendor is not set where ynf runs. | `33` |
| `bad_effort` | `--effort` is not `low`, `medium` or `high`. | `33` |
| `bad_model` | `--model` is not a plain name. | `33` |
| `not_ynh_lane` | The lane does not run ynh, so it takes no vendor, model or effort. | `33` |
| `override_conflict` | An override and `--no-override` together. | `33` |

## Environment

ynf writes OpenTelemetry where [See ynf in OpenTelemetry](../how-to/see-ynf-in-opentelemetry.md) says; the variables it reads for that are `OTEL_EXPORTER_OTLP_*`, `YNR_SPOOL`, `XDG_STATE_HOME`, `OTEL_RESOURCE_ATTRIBUTES`, `YNR_RESOURCE_ATTRIBUTES`, `TRACEPARENT` and `TRACESTATE`, listed there. The `ynr` that `doctor` asks and a factory job with `telemetry.collector` on starts is the one on `PATH`; ynf finds ynh and ynm the same way, and nowhere else. A factory job is `sweep`, `serve`, `handle` and `shadow run`; [Configuration](configuration.md#a-factory-job-with-the-collector-on) says what it does when the collector is on.

| Variable | Used for |
|---|---|
| `GITHUB_TOKEN` (or `github.token_env`) | The forge and git pushes. Falls back to `gh auth token`. |
| `YNF_CONFIG`, `YNF_FORMAT` | Fallbacks for `--config` and `--format`. |
| `YNF_GITHUB_API` | Another GitHub API base URL (tests, GitHub Enterprise). |
| `YNF_WEBHOOK_SECRET` | The secret `serve --listen` verifies GitHub webhooks against (`--webhook-secret-env` names another variable). |
| `YNF_START_TOKEN` | The bearer token `POST /start` requires (`--start-token-env` names another variable). Unset, the endpoint does not exist. |
