# Connect a tracker

Take on tickets from a source that isn't a forge. ynf reaches it itself, with its own
credentials and no model, in one of two ways: through the tracker's MCP server, as for JIRA Cloud
or Data Center below, or, for a source with no MCP server, by
[running a command of yours](#a-source-with-no-mcp-server-a-command).

## Declare it

Trackers are declared only in the factory's configuration repository, in
`.agents/factory/factory.yaml`, never in a target repository: they carry credentials. Name the
tool for each of `get`, `comment` and `label`, and say how to read the `get` tool's result with
CEL `fields`:

```yaml
trackers:
  jira:
    provider: mcp
    site: https://example.atlassian.net
    server:
      command: [jira-mcp]                  # or url: https://… with token_env
      env: [JIRA_API_TOKEN]                # and it also gets PATH, HOME and YNR_RESOURCE_ATTRIBUTES
    get:     { tool: jira_get_issue,   args: { issueKey: "{key}" } }
    comment: { tool: jira_add_comment, args: { issueKey: "{key}", body: "{text}" } }
    label:   { tool: jira_set_labels,  args: { issueKey: "{key}", labels: "{labels}" } }
    fields:
      title: result.fields.summary
      body: result.fields.description
      labels: result.fields.labels
      status: result.fields.status.name
      repo: result.fields.components[0].name    # optional: where the ticket says its code goes
      comments: result.fields.comment.comments.map(c, c.body)   # the text of each comment: see below
    closed_when: 'status in ["Done", "Won''t Do"]'
```

Map `comments` to the text of each comment on the ticket. ynf marks every comment it posts, and
with `comments` mapped it posts only if no existing comment has the mark, so a step that is
retried never comments twice. Without it ynf cannot tell, and a retry may post the same comment
again.

The tool names and argument names are your server's. Every key is in
[Configuration](../reference/configuration.md#the-configuration-repository).

A tracker with no `comment` or `label` tool takes none of those writes.

## Finish only when the signal clears

For a source where merging a fix does not prove it worked, such as an alert, add to the tracker:

```yaml
    done: cleared
    recheck_after: 24h                        # the default
    fields:
      checked_at: result.lastCheckedAt        # optional, beside the other fields
    closed_when: 'status == "resolved"'
```

The item then waits in `merged` until the ticket is closed or gone, and a signal still there
starts another round: see [When work is done](../reference/lanes.md#when-work-is-done). If the
tracker takes no comments, name a private repository in `factory.yaml`, where ynf tells a person:

```yaml
escalations: { repo: example-org/factory-escalations }   # make it private
```

## Check it

```bash
ynf trackers               # each tracker, and whether its server has the tools named above
ynf ticket jira/PLAT-881   # read one ticket exactly as start would, without starting anything
```

`ynf trackers` starts the server and lists its tools, so a mistyped tool name shows here rather
than in the middle of a run. `ynf ticket` shows the title, state, labels and repository the
`fields` produced: if one is wrong, fix its CEL and run it again.

## Let a lane find the work

Give the tracker a `search` and say how to read its result in `hits`:

```yaml
    search: { tool: jira_search, args: { jql: 'project = PLAT AND labels = ynf', pageToken: "{page}" } }
    hits:
      list: result.issues
      key: hit.key
      next: 'has(result.nextPageToken) ? result.nextPageToken : ""'
```

The query lives here, not in the lane. A lane then names the tracker and how often to look:

```yaml
intake:
  - tracker: jira
    every: 15m
```

With more than one repository enrolled, the search must say whose work it finds: put `{repo}` in
one of its arguments, or map `fields.repo`. `ynf lanes validate --repo <owner/name>` checks this,
and `ynf sweep --now` looks without waiting. See [Intake](../reference/lanes.md#intake).

## A source with no MCP server: a command

Write a program that answers for your source, and declare it:

```yaml
trackers:
  alerts:
    provider: command
    site: https://alerts.example.com
    command: [alerts-tracker]                 # ynf adds the operation and its argument
    env: [ALERTS_TOKEN]                       # and it also gets PATH and HOME
    comment: true                             # it takes comment
    label: true                               # it takes label
    done: cleared                             # optional: see above
    reports_checked_at: true                  # with cleared, if get gives checked_at
```

ynf runs the program once for each call, without a shell, with JSON on stdin and stdout to the
[published schema](../schema/command-tracker.schema.json):

| Run | stdin | stdout |
|---|---|---|
| `alerts-tracker search github.com/example-org/payments` | `{"repo": "github.com/example-org/payments"}` | `{"jobs": [{"key": "A-1", "signals": ["s1"]}]}`; `signals` is optional |
| `alerts-tracker get A-1` | `{"key": "A-1"}` | `{"ticket": {"title": "…", "state": "open", "labels": []}}`, with optional `body`, `url`, `repo` and `checked_at`; `{"ticket": null}` when there is none |
| `alerts-tracker comment A-1` | `{"key": "A-1", "marker": "<!-- … -->", "text": "…"}` | `{}` |
| `alerts-tracker label A-1` | `{"key": "A-1", "add": ["…"], "remove": []}` | `{}` |

- `search` answers for one repository, named as `host/owner/name`. No work is an empty list.
- `comment` posts `text` only if no comment on the ticket already contains `marker`, so a retried
  step never comments twice.
- A non-zero exit is an error, never an empty result, and so is output the schema does not allow.
  The end of what the program wrote on stderr is shown with the error.
- The program gets PATH, HOME, the variables named in `env` and, when ynf has them,
  `YNR_RESOURCE_ATTRIBUTES` and the trace context: nothing else of ynf's environment.

`ynf trackers` checks the program is there without running it; `ynf ticket alerts/A-1` runs
`get`.

## GitHub issues matching a query

To take a repository's own open issues by a search, with no `github.search` in each lane, declare
the query once:

```yaml
trackers:
  ghissues:
    provider: github
    source: issues
    query: 'label:"ynf:ready"'     # required
```

ynf adds `repo:<owner/name> is:issue is:open` for each enrolled repository, and takes only that
repository's issues. The jobs are the issues themselves, read, commented on and labelled through
the forge, and done when the pull request merges. A lane names the tracker:

```yaml
intake:
  - tracker: ghissues
    every: 15m
```

## Start work on a ticket

```bash
ynf start jira/PLAT-881 --repo example-org/payments
```

A tracker ticket doesn't belong to a repository, so `--repo` says where its code goes. If the
ticket names its repository in a structured field (`fields.repo`), the two must agree, which
catches the wrong ticket before anything runs. ynf comments on the ticket with the draft pull
request and labels it as the work moves.
