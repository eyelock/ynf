package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"gopkg.in/yaml.v3"
)

// ValidateYAML checks a YAML document against a JSON schema and returns every violation, so a
// hand-edited file gets all its problems at once.
func ValidateYAML(schemaJSON []byte, schemaURL string, doc []byte) error {
	sch, err := compile(schemaJSON, schemaURL)
	if err != nil {
		return err
	}
	var v any
	if err := yaml.Unmarshal(doc, &v); err != nil {
		return fmt.Errorf("yaml: %w", err)
	}
	// Round-trip through JSON so numbers and maps are the shapes the validator expects.
	j, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("yaml is not representable as JSON: %w", err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(j))
	if err != nil {
		return err
	}
	if err := sch.Validate(inst); err != nil {
		placeBadNames(err, inst)
		return &InvalidError{msg: strings.TrimSpace(err.Error()), Problems: schemaProblems(err)}
	}
	return nil
}

// nameSites is where each propertyNames of the schemas applies: the end of its location in a
// schema, and the keys to the mappings whose names it checks, "*" for any key.
// TestBadNameSites holds it to the schemas.
var nameSites = map[string][]string{
	"#/properties/lanes/propertyNames": {"lanes"},
	"/vendors/propertyNames":           {"lanes", "*", "run", "ynh", "vendors"},
}

// placeBadNames says where each badly named key is. jsonschema hands a propertyNames error its
// own working slice as the location, without copying it, so what it checks next overwrites it
// (v6.0.3): the location is found again in the document.
func placeBadNames(err error, inst any) {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return
	}
	used := map[string]int{}
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if k, ok := e.ErrorKind.(*kind.PropertyNames); ok {
			for end, keys := range nameSites {
				if !strings.HasSuffix(e.SchemaURL, end) {
					continue
				}
				// One error for each mapping that holds the name, so each takes the next.
				if found := holding(inst, keys, k.Property); len(found) > 0 {
					id := end + "\x00" + k.Property
					e.InstanceLocation = found[used[id]%len(found)]
					used[id]++
				}
			}
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
}

// holding is the paths, in order, of the mappings at keys under v that have a key of the name.
func holding(v any, keys []string, name string) [][]string {
	m := asMap(v)
	if len(keys) == 0 {
		if _, ok := m[name]; ok {
			return [][]string{{}}
		}
		return nil
	}
	next := []string{keys[0]}
	if keys[0] == "*" {
		next = slices.Sorted(maps.Keys(m))
	}
	var out [][]string
	for _, k := range next {
		for _, rest := range holding(m[k], keys[1:], name) {
			out = append(out, append([]string{k}, rest...))
		}
	}
	return out
}

func compile(schemaJSON []byte, url string) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
	if err != nil {
		return nil, fmt.Errorf("schema %s: %w", url, err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(url, doc); err != nil {
		return nil, err
	}
	return c.Compile(url)
}
