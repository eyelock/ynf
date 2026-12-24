package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestNoVendorNotice: lanes validate and lanes show say which agent runs for a ynh lane that names
// no vendor, and say nothing of a lane that names one, itself or from defaults, or runs a command.
func TestNoVendorNotice(t *testing.T) {
	const head = "version: 1\nlanes:\n"
	const lane = "  %s:\n    kind: originate\n    intake: [{github.search: q, every: 1m}]\n    when: {converged: open_pr}\n    run: %s\n"
	l := func(name, run string) string {
		return strings.Replace(strings.Replace(lane, "%s", name, 1), "%s", run, 1)
	}
	doc := head + l("bare", "{ynh: {harness: .}}") + l("named", "{ynh: {harness: ., vendor: codex}}") + l("cmd", "{command: {argv: [x]}}")
	file := writeFile(t, "lanes.yaml", doc)

	code, out, errs := runLocal(t, "--format", "json", "lanes", "validate", "--file", file)
	var v struct{ Notes []map[string]string }
	if err := json.Unmarshal([]byte(out), &v); err != nil || code != 0 {
		t.Fatalf("%d %v %s %s", code, err, out, errs)
	}
	if len(v.Notes) != 1 || v.Notes[0]["code"] != "vendor_not_set" || v.Notes[0]["path"] != "/lanes/bare/run/ynh/vendor" {
		t.Fatalf("notes: %v", v.Notes)
	}
	if code, out, errs = runLocal(t, "lanes", "validate", "--file", file); code != 0 || !strings.Contains(out, "\nnote: /lanes/bare/run/ynh/vendor: ") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if _, out, _ = runLocal(t, "lanes", "show", "--file", file); strings.Count(out, "run.ynh.vendor is not set") != 1 {
		t.Fatalf("show --file: %s", out)
	}

	named := writeFile(t, "named.yaml", "version: 1\ndefaults: {ynh: {vendor: claude}}\nlanes:\n"+l("bare", "{ynh: {harness: .}}"))
	if code, out, errs = runLocal(t, "lanes", "validate", "--file", named); code != 0 || strings.Contains(out, "note:") {
		t.Fatalf("a vendor from defaults: %d %s %s", code, out, errs)
	}
}
