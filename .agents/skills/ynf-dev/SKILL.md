---
name: ynf-dev
description: Contributor workflow for the ynf codebase. Says how to build, test, lint, find the code and ship a change. Use when changing anything in the ynf repository.
---

# Develop ynf

Read `CONTRIBUTING.md` first. It has the checks, the branches and the pull request
rules. `make help` lists every target, and the `Makefile` explains each one.

| Where | What |
|---|---|
| `cmd/ynf/` | the binary |
| `internal/` | the code; `internal/cli/` holds the commands and the usage text |
| `docs/` | the published docs; design decisions are in `docs/adr/` |
| `docs/schema/` | the published JSON schemas |
| `telemetry/registry/` | the OpenTelemetry names ynf emits |
| `sandbox/` | the live acceptance test; `sandbox/seed/` is a fixture, not this repository's code |

Run `make check` before you push. Use the Make targets, not raw `go` or
`golangci-lint`: they carry the pinned versions.
