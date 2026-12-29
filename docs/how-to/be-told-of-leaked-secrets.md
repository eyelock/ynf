# Be told of leaked secrets

Have ynf tell a person, once, about each secret scanning alert. Nothing is run: a leaked secret
has to be revoked by a person.

## Before you start

- Secret scanning is on for the repository.
- ynf's token for the repository's forge may read its alerts: the `Secret scanning alerts: read`
  permission of a fine-grained token or GitHub App, or the `repo` or `security_events` scope of a
  classic token (`public_repo` for public repositories only). The GitHub Actions job token cannot
  read them.

## Add the lane

The `ghsecrets` tracker is built in. A lane of kind `notify` has no `run`, `when` or `pr`:

```yaml
lanes:
  leaked-secrets:
    kind: notify
    intake: [{every: 1h, tracker: ghsecrets}]
```

`ynf lanes validate` refuses `ghsecrets` on any other kind, and `ynf start` refuses one of its
references, so an agent is never given a leaked secret's alert.

## Say where the person is told

An alert takes no comment, so ynf opens one issue for each job in the repository `factory.yaml`
names. Make it private:

```yaml
escalations: { repo: example-org/factory-escalations }
```

The issue holds the item, the lane and a link to the alert. ynf asks GitHub to hide the secret
(`hide_secret=true`) every time it reads, and never stores, logs or sends the value.

With no `escalations`, or if the issue cannot be opened, the item stays `ready` and ynf tries
again every [`poll.review`](../reference/configuration.md).

## Check it

```bash
ynf trackers                        # FAILs if the alerts cannot be read
ynf lanes validate --repo <owner/name>
ynf sweep --now                     # look without waiting for `every`
```

## Finish

Revoke the secret where it was issued, then resolve the alert on GitHub. The item is `escalated`
while the alert is open and `closed` once it is resolved.
