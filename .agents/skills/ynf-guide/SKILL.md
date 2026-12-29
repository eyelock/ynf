---
name: ynf-guide
description: Helps people use ynf, "your named factory", the outer loop around AI agent runs that takes tickets and pull requests and proposes draft pull requests. Answers how ynf works and walks through installing and configuring it, running ynf doctor, writing and checking lanes.yaml or factory.yaml, running a sweep or a server, inspecting and retrying items, shadow mode, and working out why an item is stuck or escalated. Use when someone mentions ynf, a factory, lanes, lanes.yaml, a sweep, or a ticket that should become a pull request. For people using ynf on their own projects. Not for changing ynf itself, so do not use it to edit, debug, test or find things in the ynf repository's source code, commands or checks.
---

# Use ynf

ynf watches tickets and pull requests, decides what the next turn should be, runs it
in a container, proposes the change as a draft pull request and follows it through CI
and review. A person always merges. A **lane** says which work to take and how to run
it. An **item** is one tracked ticket or pull request.

## Start here

```bash
ynf --help       # every command this build has
ynf version
ynf doctor       # config, store, lanes, forge, git, docker, and the optional ynh, ynm and ynr
ynf harness      # how each lane runs, and the harness it is held to
```

There is no per-command help. Run `ynf --help` alone and read the whole list.
Global flags (`--config`, `--format json`, `-v`) go **before** the command.
If `ynf` is missing: `brew install eyelock/tap/ynf`.

## Ask before you run these

`sweep`, `serve`, `start`, `handle` and `shadow run` run agents or commands and can
spend model tokens. All but `shadow run` can also push branches, open pull requests
and label or comment on tickets. `items retry|release|dismiss` and `pause|resume` change a
running factory. Say what a command will do and get a yes first. Never add
`--auto-approve` or `--interactive` unless the user asks: they remove containment
or approval prompts on this machine.

## Common jobs

| They want to | Do this | Read |
|---|---|---|
| set ynf up | `config.yaml` in `~/.agents/factory/` or `--config <path>`, a forge token, Docker | how-to/run-ynf-locally.md, reference/configuration.md |
| write a lane | `ynf lanes starters`, `ynf lanes add <name> --starter <starter> --file <path>`, `ynf lanes set <lane> <key>=<value> --file <path>` | reference/lanes.md |
| check a lanes file | `ynf lanes validate --file <path>`, `ynf lanes show --file <path>` (no config or token) | reference/cli.md |
| create a factory for many repositories | `ynf factory init <folder> --repo <owner/name> --dry-run`, then without it | reference/configuration.md |
| take on one ticket now | `ynf ticket <ref>` to read it, then `ynf start <ref>` | reference/cli.md |
| run unattended | `ynf sweep --until-settled --lane <name>`, or `ynf serve` | how-to/run-ynf-locally.md |
| run as a job or in CI | factory image, `ynf handle` | how-to/run-the-factory-image.md |
| use JIRA, another tracker or a command as a tracker | `ynf trackers` checks each one | how-to/connect-a-tracker.md |
| fix code scanning alerts | the built-in `ghcodescan` tracker | how-to/fix-code-scanning-alerts.md |
| fix Dependabot alerts | the built-in `ghdeps` tracker | how-to/fix-dependency-alerts.md |
| be told of leaked secrets | a `notify` lane with `ghsecrets` | how-to/be-told-of-leaked-secrets.md |
| see what happened | `ynf items ls`, `ynf items show <item>`, `ynf items log <item>`, `ynf stats`, `ynf replay <item>` | tutorial/ynf/04-what-it-decided-and-why.md |
| put a stuck item back | fix the cause, then `ynf items retry <item>` | tutorial/ynf/06-when-things-go-wrong.md |
| stop a lane | `ynf pause <lane> --reason <text>`, later `ynf resume <lane> --reason <text>` | tutorial/ynf/06-when-things-go-wrong.md |
| measure a lane before trusting it | `ynf shadow run <lane>`, `shadow grade`, `shadow report` | how-to/measure-a-lane-with-shadow-mode.md |
| traces and metrics | `ynf telemetry registry` lists the names | how-to/see-ynf-in-opentelemetry.md |

An item is named `owner/name#number`.

## Known traps

- ynf reads `lanes.yaml` from the repository's **default branch**. A local edit does
  nothing until it is merged.
- A lane added with `lanes add` is switched off (`enabled: false`).
- A repository with no CI never reaches `in_review`. The item escalates after the
  lane's `no_ci_after` (30 minutes by default). `ynf doctor` warns about it.
- `items retry` works only on escalated or quarantined items. When the problem was
  fixed another way, `items dismiss <item> --reason <text>` closes one (`--undo` takes
  it back, unless the job has a later round). `items ls` hides dismissed items; `--all` shows them.
- Set `run.ynh.vendor` on a ynh lane. Without it, current builds run `claude`
  whatever the harness or `YNH_VENDOR` says.
- `.agents/**` and `.github/workflows/**` are protected paths: no lane can change them.
- `lanes validate` needs the network for a lane that pins its harness to a repository.

## Exit codes

`0` success, `2` usage, `20` an adapter failed (forge, git, docker, store),
`30` invalid config or lanes, or `doctor` found a problem, `31` `sweep
--until-settled` timed out, `32` `replay` differs, `33` `start` refused the item,
`34` a file changed since it was shown.

## Answer from what you can check

The ynf repository is usually not in the user's project. Check in this order:

1. The installed CLI: `ynf --help`, `ynf doctor`, `ynf schema lanes`, `ynf schema factory`.
2. The published docs. Fetch the raw page, `https://eyelock.github.io/ynf/<path>`,
   with a path from the table above. Start at
   `https://eyelock.github.io/ynf/README.md` or `.../reference/README.md`. A `#/...`
   URL returns an empty shell page.

The docs describe the latest release, so a newer or older build can differ. If a
command here is not in `ynf --help`, this build does not have it: say so.
