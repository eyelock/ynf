package policy

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/eyelock/ynf"
)

// DottedPath turns the dotted form of a setting (run.ynh.focus, when.outcome.stuck) into its JSON
// Pointer under root, which is /lanes/<name> or /defaults. Keys hold dots, so it is matched against
// the schema's keys, and refused when it matches none, or could mean two things.
func DottedPath(root []string, dotted string) (string, error) {
	var schema map[string]any
	if err := json.Unmarshal(ynf.LanesSchema, &schema); err != nil {
		return "", err
	}
	defs := asMap(schema["$defs"])
	name := "lane"
	if root[0] == "defaults" {
		name = "laneDefaults"
	}
	found := matchDotted(defs, asMap(defs[name]), dotted)
	switch len(found) {
	case 0:
		return "", refuse(ReasonBadChange, "%q is not a setting ynf knows", dotted)
	case 1:
		return Pointer(append(slices.Clone(root), strings.Split(found[0], "\x00")...)...), nil
	}
	return "", refuse(ReasonBadChange, "%q could mean more than one setting: give its path to lanes edit", dotted)
}

// hasSettings reports a schema node with named settings under it.
func hasSettings(defs, node map[string]any) bool {
	if ref, ok := node["$ref"].(string); ok {
		return hasSettings(defs, asMap(defs[ref[strings.LastIndex(ref, "/")+1:]]))
	}
	return len(asMap(node["properties"])) > 0
}

// matchDotted is every way rest is a path of keys under node, each joined with NULs.
func matchDotted(defs, node map[string]any, rest string) []string {
	if ref, ok := node["$ref"].(string); ok {
		return matchDotted(defs, asMap(defs[ref[strings.LastIndex(ref, "/")+1:]]), rest)
	}
	out := map[string]bool{}
	for _, word := range []string{"oneOf", "anyOf"} {
		alts, _ := node[word].([]any)
		for _, a := range alts {
			for _, f := range matchDotted(defs, asMap(a), rest) {
				out[f] = true
			}
		}
	}
	step := func(key string, sub map[string]any) {
		if key == rest {
			out[key] = true
			return
		}
		if tail, ok := strings.CutPrefix(rest, key+"."); ok {
			for _, f := range matchDotted(defs, sub, tail) {
				out[key+"\x00"+f] = true
			}
		}
	}
	for k, sub := range asMap(node["properties"]) {
		step(k, asMap(sub))
	}
	for pattern, sub := range asMap(node["patternProperties"]) {
		re := regexp.MustCompile(pattern)
		// A key may hold a dot, so try every place the key could end.
		for i := 1; i <= len(rest); i++ {
			if (i == len(rest) || rest[i] == '.') && re.MatchString(rest[:i]) {
				step(rest[:i], asMap(sub))
			}
		}
	}
	if values, ok := node["additionalProperties"].(map[string]any); ok && rest != "" {
		if hasSettings(defs, values) {
			// A mapping whose values have settings of their own, such as vendors: the key
			// ends at the first dot, since none of its names holds one.
			name, _, _ := strings.Cut(rest, ".")
			step(name, values)
		} else {
			// A mapping with any keys, such as sensor_scope: what remains is the key.
			out[rest] = true
		}
	}
	return slices.Sorted(maps.Keys(out))
}
