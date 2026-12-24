# Performance

What ynf's commands cost, measured on 2026-12-24 with [`scripts/perf.py`](https://github.com/eyelock/ynf/blob/develop/scripts/perf.py),
on the latest release, 0.6.0, and on `develop` at 0e4e982. The two do not differ beyond noise. The
times are ynf's own, plus its git: the agent is a shell one-liner and GitHub is a local fake.

## Run it again

```bash
make build
python3 scripts/perf.py --ynf 0.7.0=/path/to/a/release/ynf --ynf develop=bin/ynf \
  --items 100,1000,5000 --runs 5 --docker
python3 scripts/perf.py --ynf develop=bin/ynf --items 100 --only store,runs --with ynh,ynm,ynr
```

The full run takes about half an hour. Everything is written in a new temporary folder, with its own
`HOME`, `XDG_STATE_HOME`, `YNH_HOME` and `YNR_SPOOL`, and nothing leaves the machine. `--help` lists
the options.

## Method

- **Machine:** Apple M2, 8 cores, 16 GB, macOS 27.3.1, git 2.54.0, Docker 27.4.0. Load average was
  2 to 12 while measuring.
- **Repository:** 2000 Go files of about 4 KB each and 500 commits, unless a table says otherwise. A
  local bare repository stands in for GitHub's git.
- **GitHub:** a local server. It adds no delay unless a table says 100 ms for each request.
- **Store:** SQLite, with 100, 1000 and 5000 items (1.4, 14 and 68 MB). One item is worked to a
  draft pull request and then copied with its log of 6 entries, so every item is in review.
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

Times in ms, on `develop`, by the number of items in the store.

| Command | 100 | 1000 | 5000 |
|---|---|---|---|
| `lanes validate`, with or without `--repo` | 20-30 | 18-20 | 16-18 |
| `items show`, `items log`, `replay`, `items release`, `shadow ls` | 19-22 | 17-18 | 16-17 |
| `items ls` | 24 | 34 | 110 |
| `lanes show`, `harness`, `forges`, `trackers`, `ticket` | 42-74 | 25-66 | 24-49 |
| `pause`, `resume` | 53-56 | 39-41 | 39 |
| `doctor` | 137 | 95 | 74 |
| `stats` | 62 | 91 | 291 |
| `sweep`, nothing due | 66 | 136 | 556 |
| `handle`, an issue event | 83 | 133 | 467 |
| `handle`, a schedule event | 67 | 122 | 475 |

With `ynm` on `PATH` and a store for it, `doctor` takes 280 ms, 200 ms of it `ynm` starting.

## A sweep with items due

An item in review is due again after `poll.review`, 5 minutes by default, and `ynf serve` sweeps
every minute. Times on `develop`; each due item is one open pull request and costs 7 API requests,
made one after another.

| Items due | Delay per request | 100 items | 1000 items | 5000 items |
|---|---|---|---|---|
| 10 | none | 0.24 s | 0.39 s | 1.5 s |
| 100 | none | 1.9 s | 2.8 s | 10 s |
| 10 | 100 ms | 8.5 s | 8.7 s | 10 s |
| 100 | 100 ms | 77 s | 78 s | 90 s |

## Runs

One ticket to a draft pull request, with 100 items in the store. In the delayed `sweep`, one or
two items already in the store were due as well.

| Command | 0.6.0 | develop | develop, 100 ms per request |
|---|---|---|---|
| `start` | 786 ms | 795 ms | 2.8 s |
| `start`, the repository not cloned yet | 936 ms | 891 ms | 2.9 s |
| `start --detach` | 42 ms | 39 ms | 1.1 s |
| `sweep`, one new ticket | 796 ms | 745 ms | 2.9 s |
| `handle`, one new ticket | 845 ms | 752 ms | 2.8 s |
| `shadow run`, 1 candidate | 765 ms | 690 ms | 1.8 s |
| `shadow run`, 5 candidates | 3.4 s | 3.1 s | 5.1 s |
| `start`, docker executor | 986 ms | 944 ms | |

- **Where `start` goes** (about 0.8 s): `git checkout` of the whole repository 190 ms, `git add`,
  `commit`, `fetch`, `push` and `clone` together about 250 ms, and after the last log line, which
  includes removing the checkout, about 120 ms (traced once by hand). The fake's 18 requests take
  about 10 ms.
- **At 100 ms per request** `start` makes 18 requests in series: about 2 s of its 2.8 s. Six of them
  read the same issue and three the same repository.
- **The docker executor** adds `docker run`, about 215 ms. The first container of each series took
  2.4 to 3.5 s.
- **Telemetry:** without `YNR_SPOOL`, `start` was 695 ms against 795 ms.
- **Memory and hooks:** a run that opens a pull request did not call `ynm`. ynf has no hooks of its
  own.
- **A store of 5000 items** adds about 0.25 s to `start`.

## Repository size

`start` to a draft pull request, by the number of files in the repository.

| Files | 0.6.0 | develop | `git checkout` alone |
|---|---|---|---|
| 200 | 327 ms | 325 ms | 26 ms |
| 2000 | 711 ms | 711 ms | 195 ms |
| 10,000 | 1.9 s | 2.1 s | 950 ms |

## The slow cases

1. **Each step of an item reads every item in the store**, to count the lane's open proposals
   (`laneFacts`). 100 due items take 1.9 s with 100 items in the store and 10 s with 5000. A sweep
   and `handle` also read them all, which is most of their 0.5 s at 5000.
2. **A run writes and removes the whole repository.** Each step makes a full checkout, so the time
   follows the repository's size, and `shadow run` pays it for each candidate.
3. **A sweep's API requests are serial, and some are repeated.** 100 open pull requests at 100 ms a
   request take 77 s, longer than the minute between `serve`'s sweeps.

## Not measured

A lane run by ynh, so its hooks and what ynf adds around them; a lane with an egress `allow` list, or
one that builds an image; `serve` and its webhooks; the S3 store; an MCP tracker; the real GitHub
and a remote git; Linux.
