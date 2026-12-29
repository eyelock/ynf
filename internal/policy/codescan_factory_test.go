package policy

import "testing"

// TestFactoryTrackersByProvider: each provider takes its own settings and no other's.
func TestFactoryTrackersByProvider(t *testing.T) {
	for entry, ok := range map[string]bool{
		"{provider: github, source: code-scanning}":                                     true,
		"{provider: github, source: code-scanning, min_severity: low, group_by: alert}": true,
		"{provider: github}": false,
		"{provider: github, source: code-scanning, site: 'https://x.example'}": false,
		"{provider: mcp}": false,
		"{provider: mcp, site: 'https://x.example', server: {}, get: {tool: g}, fields: {title: a, labels: b, status: c}, min_severity: low}": false,
	} {
		_, err := LoadFactory([]byte("version: 1\nrepos: [o/r]\ntrackers:\n  a: " + entry + "\n"))
		if (err == nil) != ok {
			t.Errorf("%s: %v", entry, err)
		}
	}
}
