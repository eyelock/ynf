package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The blocks an agent ends its final message with, to say what its change is (ynf #359).
var (
	prTitleRe       = regexp.MustCompile(`(?s)<pr-title>(.*?)</pr-title>`)
	prDescriptionRe = regexp.MustCompile(`(?s)<pr-description>(.*?)</pr-description>`)
)

// lastBlock is the content of the last block re finds in s.
func lastBlock(re *regexp.Regexp, s string) string {
	m := re.FindAllStringSubmatch(s, -1)
	if len(m) == 0 {
		return ""
	}
	return m[len(m)-1][1]
}

// trajectoryText reads the pull request title and description from a ynh trajectory: from the
// latest assistant message that has a title block. It reads ynh's own record of what the agent
// said, so it does not depend on a vendor. The text is the agent's, and so untrusted.
func trajectoryText(path string) (title, description string) {
	// The run can write here: read only a regular file, never through a link it left.
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return "", ""
	}
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return "", ""
	}
	for l := range strings.SplitSeq(string(b), "\n") {
		var ev struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal([]byte(l), &ev) != nil || ev.Type != "assistant_message" {
			continue
		}
		var msg string
		if json.Unmarshal(ev.Data, &msg) != nil {
			continue
		}
		if t := lastBlock(prTitleRe, msg); t != "" {
			title, description = t, lastBlock(prDescriptionRe, msg)
		}
	}
	return title, description
}
