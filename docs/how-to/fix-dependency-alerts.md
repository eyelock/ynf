# Fix Dependabot alerts

Have a lane update the packages Dependabot has alerts for: one job and one pull request for each
package, finished only when its alerts close.

## Before you start

- Dependabot alerts are on for the repository.
- ynf's token for the repository's forge may read them: the `Dependabot alerts: read` permission
  of a fine-grained token or GitHub App, or the `security_events` scope of a classic token
  (`public_repo` for public repositories only). GitHub's documentation gives the GitHub Actions
  job token `vulnerability-alerts: read` for them; ynf has not been run that way, so check with
  `ynf trackers` first.
- Use this lane or Dependabot's own security updates, not both: each opens a pull request for the
  same alert. Turn security updates off in the repository's settings and leave alerts on.

## Add the lane

The `ghdeps` tracker is built in, so there is nothing to declare. In `lanes.yaml`, naming your
own harness's focus:

```yaml
lanes:
  dependencies:
    kind: originate
    intake: [{every: 24h, tracker: ghdeps}]
    run: {ynh: {harness: ., focus: dependency-fix}}
    when: {converged: open_pr}
```

An alert with no patched version is left out, as there is nothing to update to.

To change how long an alert may stay open after a merge before a new round, declare the tracker in
the configuration repository's `factory.yaml`:

```yaml
trackers:
  ghdeps: {provider: github, source: dependabot, recheck_after: 48h}   # default 24h
```

## Say where a person is told

An alert takes no comment and no label. Before there is a pull request, an escalation reaches a
person only as an issue in the repository `factory.yaml` names. The item and the issue name the
package, so make that repository private:

```yaml
escalations: { repo: example-org/factory-escalations }
```

## Check it

```bash
ynf trackers                        # FAILs if the alerts cannot be read
ynf lanes validate --repo <owner/name>
ynf sweep --now                     # look without waiting for `every`
```

## What happens

- Each job's task lists every open alert's manifest, vulnerable range, first patched version,
  summary and link, quoted as ticket text is.
- Guards and templates see the labels `ecosystem:`, `package:` and `severity:` (the highest in
  the job). A character a label cannot hold, such as the `@` of an npm scope, reads as `-`.
- After the merge the item waits in `merged`. Alerts all closed: `done`. Still open after
  `recheck_after`: a second round, and after two merged fixes that did not clear it, a person. See
  [When work is done](../reference/lanes.md#when-work-is-done).
