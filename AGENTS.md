# ynf

ynf is the outer loop around agent runs: it takes tickets and pull requests and
proposes draft pull requests. This file is for people and agents changing ynf. To use
ynf, see `README.md` and `docs/`.

## Working here

- Follow `CONTRIBUTING.md`: Gitflow, pull requests into `develop`, never commit to
  `develop` or `main`.
- `make check` must pass before a push. `make help` lists the other targets.
- The `ynf-dev` skill (`.agents/skills/ynf-dev/`) says where the code lives.

## Agent content

Everything this repository ships for agents is under `.agents/`:

| Path | What it is |
|---|---|
| `.agents/skills/ynf-guide/` | the one skill for people **using** ynf. The `ynf-guide` plugin (the manifests at the repository root) is this skill alone |
| `.agents/skills/ynf-dev/` | for people **developing** ynf. The `ynf-dev` plugin is the whole `.agents/` folder |
| `.agents/harness/plugin.json` | the `ynf-dev` harness: sensors, profiles, focuses and included skills |

The `code-scanning-fix` focus is called by factories. Do not rename it.
