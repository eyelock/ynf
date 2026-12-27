# Performance

What ynf's commands cost, measured on 2026-12-24 and 2026-12-25 with [`scripts/perf.py`](https://github.com/eyelock/ynf/blob/develop/scripts/perf.py),
on the latest release, 0.6.0, and on `develop` at 0e4e982. The two do not differ beyond noise. The
times are ynf's own, plus its git: the agent is a shell one-liner and GitHub is a local fake.
[A ynh lane](#a-ynh-lane) was measured on 2026-12-26, with `develop` at 122b2b0.

## Run it again

```bash
make build
python3 scripts/perf.py --ynf 0.7.0=/path/to/a/release/ynf --ynf develop=bin/ynf \
  --items 100,1000,5000 --runs 5 --docker
python3 scripts/perf.py --ynf develop=bin/ynf --items 100 --only store,runs --with ynh,ynm,ynr
python3 scripts/perf.py --ynf 0.7.0=/path/to/a/release/ynf --ynf develop=bin/ynf \
  --items 100 --runs 9 --only ynh --with ynh
```

The full run takes about half an hour. Everything is written in a new temporary folder, with its own
`HOME`, `XDG_STATE_HOME`, `YNH_HOME` and `YNR_SPOOL`, and nothing leaves the machine. `--help` lists
the options.

## Method

- **Machine:** Apple M2, 8 cores, 16 GB, macOS 27.3.1, git 2.54.0, Docker 27.4.0. Load average was
  2 to 12 on 2026-12-24 and 3 to 9 on 2026-12-25.
- **Dates:** the tables for commands that read and edit, for sweeps with items due and for runs with a
  delay, and the `shadow report` row, are from 2026-12-25. The rest is from 2026-12-24.
- **Repository:** 2000 Go files of about 4 KB each and 500 commits, unless a table says otherwise. A
  local bare repository stands in for GitHub's git.
- **GitHub:** a local server. It adds no delay unless a table says 100 ms for each request.
- **Store:** SQLite, with 100, 1000 and 5000 items (1.4, 14 and 68 MB). One item is worked to a
  draft pull request and then copied with its log of 6 entries, so every item is in review (the
  tables below, except [a step](#a-step-by-stored-items)).
- **Runs:** each command runs once and then 5 more times. The tables give the median of the later
  runs, which are warm. The first run, with the store just built, was close to the median except
  where a note says otherwise. The operating system's file cache was not emptied. Sweeps with a
  simulated delay ran once. Start-up and repository size were repeated on a quieter machine (15 and
  7 runs).
- **Where the time goes** comes from one more run of a command with git's trace2 log, shims around
  `ynh`, `ynm`, `ynr` and `docker`, and the fake server's request log.

## Start-up

| Command | 0.6.0 | develop |
|---|---|---|
| `version`, `help`, `telemetry registry` | 13-14 ms | 13-14 ms |
| The first start of a new copy of the binary | 351 ms | 384 ms |

The first start is macOS checking a binary it has not seen.

## Commands that read and edit

Times in ms, as 0.6.0 / `develop`, by the number of items in the store.

| Command | 100 | 1000 | 5000 |
|---|---|---|---|
| `lanes validate`, with or without `--repo` | 17-19 / 18-20 | 17-19 / 17-20 | 17-20 / 19-20 |
| `items show`, `items log`, `replay`, `items release`, `shadow ls` | 16-17 / 17-18 | 17-18 / 16-17 | 17-18 / 17-33 |
| `items ls` | 19 / 19 | 38 / 36 | 112 / 96 |
| `lanes show --repo`, `harness`, `forges`, `trackers`, `ticket` | 23-50 / 25-43 | 24-43 / 24-40 | 25-39 / 25-50 |
| `pause`, `resume` | 39-43 / 39-41 | 42-52 / 41 | 42 / 44-52 |
| `doctor` | 64 / 51 | 68 / 80 | 51 / 51 |
| `stats` | 53 / 47 | 94 / 93 | 325 / 268 |
| `sweep`, nothing due | 63 / 55 | 152 / 147 | 595 / 514 |
| `handle`, an issue event | 64 / 64 | 143 / 138 | 491 / 508 |
| `handle`, a schedule event | 62 / 48 | 135 / 126 | 502 / 441 |

With `ynm` on `PATH` and a store for it, `doctor` takes 280 ms on `develop`, 200 ms of it `ynm`
starting. This was not run on 0.6.0.

The commands that show and change factory and lanes files work on local files and do not read the
store. The lanes file here has 10 lanes (2.4 KB).

| Command | 0.6.0 | develop |
|---|---|---|
| `factory show` | 17 | 18 |
| `factory edit`, one setting | 22 | 23 |
| `factory init` | 29 | 23 |
| `lanes show --file` | 34 | 23 |
| `lanes edit`, one setting | 36 | 34 |
| `lanes set` | 46 | 31 |
| `lanes unset` | 46 | 33 |
| `lanes remove` | 40 | 30 |
| `lanes add --copy` | 64 | 44 |
| `lanes starters` | 18 | 25 |

## A sweep with items due

An item in review is due again after `poll.review`, 5 minutes by default, and `ynf serve` sweeps
every minute. Times are 0.6.0 / `develop`; each due item is one open pull request and costs 7 API
requests, made one after another.

| Items due | Delay per request | 100 items | 1000 items | 5000 items |
|---|---|---|---|---|
| 10 | none | 0.21 / 0.19 s | 0.45 / 0.41 s | 1.7 / 1.4 s |
| 100 | none | 1.8 / 1.5 s | 3.2 / 2.8 s | 12 / 12 s |
| 10 | 100 ms | 8.8 / 8.5 s | 8.8 / 9.1 s | 9.9 / 10 s |
| 100 | 100 ms | 77 / 78 s | 78 / 80 s | 86 / 86 s |

## Runs

One ticket to a draft pull request, with 100 items in the store. In the delayed `sweep`, one or
two items already in the store were due as well.

| Command | 0.6.0 | develop | 0.6.0, 100 ms per request | develop, 100 ms per request |
|---|---|---|---|---|
| `start` | 786 ms | 795 ms | 2.7 s | 2.6 s |
| `start`, the repository not cloned yet | 936 ms | 891 ms | 2.8 s | 2.8 s |
| `start --detach` | 42 ms | 39 ms | 1.0 s | 1.0 s |
| `sweep`, one new ticket | 796 ms | 745 ms | 2.7 s | 3.4 s |
| `handle`, one new ticket | 845 ms | 752 ms | 2.7 s | 3.1 s |
| `shadow run`, 1 candidate | 765 ms | 690 ms | 1.8 s | 2.2 s |
| `shadow run`, 5 candidates | 3.4 s | 3.1 s | 5.1 s | 5.8 s |
| `shadow report` | 17 ms | 17 ms | 18 ms | 18 ms |
| `start`, docker executor | 986 ms | 944 ms | not run | not run |

A delayed `sweep` took 2.7 to 4.5 s on either binary, by how many stored items were due with the new
ticket. The notes below are from `develop`.

- **Where `start` goes** (about 0.8 s): `git checkout` of the whole repository 190 ms, `git add`,
  `commit`, `fetch`, `push` and `clone` together about 250 ms, and after the last log line, which
  includes removing the checkout, about 120 ms (traced once by hand). The fake's 18 requests take
  about 10 ms.
- **At 100 ms per request** `start` makes 18 requests in series: about 2 s of its 2.6 to 2.8 s. Six of them
  read the same issue and three the same repository.
- **The docker executor** adds `docker run`, about 215 ms. The first container of each series took
  2.4 to 3.5 s.
- **Telemetry:** without `YNR_SPOOL`, `start` was 695 ms against 795 ms.
- **Memory and hooks:** a run that opens a pull request did not call `ynm`. ynf has no hooks of its
  own.
- **A store of 5000 items** adds about 0.25 s to `start`.

## A ynh lane

The same `start`, on a lane run by ynh 0.19.3 with its harness in a folder, with 100 items in the
store and no delay. The agent is a stand-in for the `claude` CLI that changes one file and ends its
turn at once. It takes about 30 ms to start (it is a Python script). ynh converges only when a
blocking sensor passes, so each harness has one, the command `true`. Times are medians of 9 warm
runs, with a load average of 3 to 4.

| Lane | 0.6.0 | develop |
|---|---|---|
| Command runner | 758 ms | 770 ms |
| ynh, a harness with 1 sensor | 982 ms | 1061 ms |
| ynh, the same with 4 hooks, each `true` | 998 ms | 1021 ms |

The first run of each series took 783 to 1398 ms.

- **What a ynh lane adds** is 0.22 to 0.29 s. `ynh agent run` took 0.30 to 0.35 s in one traced run
  of each, which includes the stand-in and the sensor.
- **Hooks** are run by the vendor's CLI, not by ynf or ynh. ynh writes each hook's command,
  unchanged, into the plugin it gives the CLI, and ynf runs none of its own. The stand-in runs no
  hooks, so what the real CLI takes to run one is not measured here: it is at least the time of the
  hook's command, each time the hook fires. Having 4 hooks in the harness made no difference beyond
  noise to the run.

## Repository size

`start` to a draft pull request, by the number of files in the repository.

| Files | 0.6.0 | develop | `git checkout` alone |
|---|---|---|---|
| 200 | 327 ms | 325 ms | 26 ms |
| 2000 | 711 ms | 711 ms | 195 ms |
| 10,000 | 1.9 s | 2.1 s | 950 ms |

## A step, by stored items

A step reads its lane's open proposals, not every item
([ynf #347](https://github.com/eyelock/ynf/issues/347)). Measured on 2026-12-26 with `start` on an
item already in review, which is one step and no sweep, with 100 open proposals and the other items
done. Times are the range of three medians of 5 runs, the two binaries taking turns, on a machine
with a load average of 8 to 14.

| Items in the store | 100 | 1000 | 5000 |
|---|---|---|---|
| `develop` at 122b2b0, which reads every item | 71-105 ms | 68-87 ms | 146-156 ms |
| with open proposals listed | 69-83 ms | 51-62 ms | 65-69 ms |

The tables above were measured before this, with every stored item in review. `scripts/perf.py` now
leaves 100 in review and the rest done.

## Checkouts

A step checks the repository out only when it runs the lane. A step that only watches, such as one
that reads a pull request's checks or reviews, makes no checkout. The fetch into ynf's mirror of the
repository is separate and copies no files.

| Checkout | How often | Why it is needed |
|---|---|---|
| A run | Once for each attempt, retries included | The agent and the sensors read and write the whole tree and its `.git`. A reused one would carry over what the last run left: edits, ignored files, tool caches and git config, which ynf's own commit and push would then read. A retry can also start from another commit, the branch already proposed. [ADR-007](../adr/007-executor-and-containment.md) |
| A `shadow run` candidate | Once for each candidate | Each starts from the commit before its own fix, and is a run like any other. |
| The `shadow run` harness pin | At most once for each repository in a run | Where the harness is a folder in the repository, or ynf builds the agent image, it is taken from the default branch and used for every candidate. |

A checkout is a local clone of the mirror, which hardlinks git's objects on the same filesystem, so
what grows with the repository is writing its files. Nothing here was changed for
[ynf #348](https://github.com/eyelock/ynf/issues/348): the times before and after it are those in
[repository size](#repository-size). Run again on 2026-12-26, on `develop` at 122b2b0, `start` took
389 ms at 200 files, 805 ms at 2000 and 2.7 s at 10,000, with a load average of 4 to 22, and one
`git checkout` each time.

## The slow cases

1. **A sweep and `handle` read every item in the store**, for the lanes' numbers and to find the
   items an event touches. That is most of their 0.5 s at 5000 items. A single step no longer does:
   see [a step, by stored items](#a-step-by-stored-items).
2. **A run writes and removes the whole repository.** Each attempt at a run has a checkout of its
   own, so the time follows the repository's size, and `shadow run` pays it for each candidate.
   Isolation needs each one: see [checkouts](#checkouts).
   [ynf #348](https://github.com/eyelock/ynf/issues/348).
3. **A sweep's API requests were serial, and some were repeated.** Since fixed: see
   [API requests](#api-requests).
   [ynf #349](https://github.com/eyelock/ynf/issues/349).

## API requests

The tables above are from before [ynf #349](https://github.com/eyelock/ynf/issues/349). Since then:

- A command reads the repository's default branch and each branch's required checks once. `serve`
  reads them again at each sweep, with the lanes.
- A step, and `start` with its first step, reads the ticket once. It reads it again only after ynf
  writes its labels, and after a run, which can take long enough for the ticket to change.
- A pull request's check runs, commit statuses, reviews and required checks are asked for
  together, after the pull request itself.

Measured on 2026-12-26 with `scripts/perf.py`, on `develop` at 122b2b0 and with the change, at 100 ms
for each request. One run each, load average 2 to 24.

| Sweep, items due | 100 items in the store | 1000 | 5000 |
|---|---|---|---|
| 10, before / after | 8.7 / 4.7 s | 9.4 / 5.1 s | 10 / 5.9 s |
| 100, before / after | 76 / 37 s | 83 / 40 s | 89 / 46 s |

A due item with an open pull request costs 5 requests, down from 7. `start` makes 12 requests,
down from 18, and takes 2.1 s, down from 2.7 s.

## Not measured

A real vendor CLI, so its start, its model and its running of hooks; a ynh lane in docker, or with a
pinned harness or one that includes others; a lane with an egress `allow` list, or one that builds an
image; `serve` and its webhooks; the S3 store; an MCP tracker; the real GitHub
and a remote git; Linux.
