// Package ghkey is what the trackers of a GitHub repository's alerts share: how a key holds a
// name, and how a repository and a label are written.
package ghkey

import (
	"net/url"
	"strings"
)

// Part makes a name safe in a key: no space, no slash (so a reference can be written
// <tracker>/<key>), no colon (which separates a key's parts), no # (which ends an issue key) and
// no "..", which a branch cannot hold.
func Part(s string) string {
	s = strings.ReplaceAll(url.PathEscape(s), ":", "%3A")
	s = strings.ReplaceAll(s, "~", "%7E")
	s = strings.ReplaceAll(s, "%2F", "~")
	return strings.ReplaceAll(s, "..", ".%2E")
}

// Unpart reads what Part wrote.
func Unpart(s string) (string, error) { return url.PathUnescape(strings.ReplaceAll(s, "~", "%2F")) }

// Name is a repository's owner/name, without the forge's host.
func Name(repo string) string {
	if p := strings.Split(repo, "/"); len(p) == 3 {
		return p[1] + "/" + p[2]
	}
	return repo
}

// Label makes a name one a label can hold.
func Label(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._/-", r) {
			return r
		}
		return '-'
	}, s)
}
