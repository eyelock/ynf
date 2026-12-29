# Fix code scanning alerts

Have a lane fix GitHub code scanning alerts: one job and one pull request for each rule, finished
only when a later analysis no longer finds it.

## Before you start

- Code scanning runs on the repository's default branch.
- ynf's token for the repository's forge may read its code scanning alerts: the
  `Code scanning alerts: read` permission of a fine-grained token or GitHub App, or the
  `security_events` scope of a classic token.

## Add the lane

The `ghcodescan` tracker is built in, so there is nothing to declare. In `lanes.yaml`:

```yaml
lanes:
  code-scanning:
    kind: originate
    intake: [{every: 24h, tracker: ghcodescan}]
    run: {ynh: {harness: ., focus: code-scanning-fix, profile: security}}
    when: {converged: open_pr}
```

The harness needs the focus and the profile the lane names. ynf reads each enrolled repository
with its own forge and token, and takes alerts of `high` and `critical` security severity. An
alert with no security severity level is left out.

## Change what is taken

To use other settings, declare the tracker in the configuration repository's `factory.yaml`:

```yaml
trackers:
  ghcodescan:
    provider: github
    source: code-scanning
    min_severity: medium   # low, medium, high (the default) or critical
    group_by: rule         # the default; alert makes one job for each alert
    recheck_after: 24h     # the default
```

## Say where a person is told

An alert takes no comment and no label. Before there is a pull request, an escalation reaches
a person only as an issue in the repository `factory.yaml` names. The issue holds the item, the
lane and a link to the alerts; the item and the link name the rule, so make the repository
private:

```yaml
escalations: { repo: example-org/factory-escalations }
```

## Check it

```bash
ynf trackers                                  # FAILs if the alerts cannot be read
ynf lanes validate --repo <owner/name>
ynf sweep --now                               # look without waiting for `every`
```

Code scanning that is off, has never run, or that the token may not read is an error on
`ynf trackers`, `ynf doctor` and the sweep. It is never read as "no alerts".

## What happens

- Each job's task lists every open alert's file, line, message and link, quoted as ticket text is.
- Guards and templates see the labels `tool:`, `rule:` and `severity:` (the highest in the job).
- An alert that appears under a rule already in progress joins that job.
- After the merge the item waits in `merged`. Alerts all fixed or dismissed: `done`. Still open
  after `recheck_after` and after an analysis later than the merge: a second round, and after two
  merged fixes that did not clear it, a person. See
  [When work is done](../reference/lanes.md#when-work-is-done).
