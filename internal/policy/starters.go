package policy

// Starter is a lane built into ynf to add to a lanes file. It names no vendor and no key, and it
// is switched off.
type Starter struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// lane is the lane as it is written under lanes, at no indentation, after "name:".
	lane string
}

// Starters is every built-in starter.
var Starters = []Starter{
	{
		Name:        "command",
		Description: "Runs a command of yours on each labelled issue and opens a pull request with what it changed.",
		lane: `
  enabled: false
  kind: originate
  intake:
    - github.search: 'is:issue is:open label:"ynf:ready"'
      every: 15m
  run:
    runner: command
    command:
      # Replace these with your command and an image it runs in. Exit 0 means it finished.
      argv: [sh, ./scripts/fix.sh]
      image: debian:bookworm-slim
  when:
    converged: open_pr
`,
	},
	{
		Name:        "agent",
		Description: "Runs a ynh agent, with the repository's own harness, on each labelled issue and opens a pull request.",
		lane: `
  enabled: false
  kind: originate
  intake:
    - github.search: 'is:issue is:open label:"ynf:ready"'
      every: 15m
  run:
    runner: ynh
    ynh:
      # The repository's own harness, in .agents/harness.
      harness: .
      auto_approve: edits
  when:
    converged: open_pr
`,
	},
}

func starter(name string) (Starter, bool) {
	for _, s := range Starters {
		if s.Name == name {
			return s, true
		}
	}
	return Starter{}, false
}
