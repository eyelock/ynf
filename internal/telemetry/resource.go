package telemetry

import (
	"net/url"
	"os"
	"strings"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
)

// SessionResourceEnv is ynr's session resource variable (ynr ADR-006): what describes the session
// ynf runs in, in the format of OTEL_RESOURCE_ATTRIBUTES, under a name vendors that drop that
// one leave alone. ynf starts no session itself, so what it starts gets it unchanged.
const SessionResourceEnv = "YNR_RESOURCE_ATTRIBUTES"

// ChildSessionResource is the variable as a NAME=value entry, for a process ynf starts with an
// environment it builds itself. There is none when the variable is unset.
func ChildSessionResource() []string {
	if v, ok := os.LookupEnv(SessionResourceEnv); ok {
		return []string{SessionResourceEnv + "=" + v}
	}
	return nil
}

// sessionAttributes reads SessionResourceEnv from environ. A pair it cannot parse is skipped and
// the rest kept, and service.* is ignored: a tool describes itself.
func sessionAttributes(environ []string) []attribute.KeyValue {
	var value string
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == SessionResourceEnv {
			value = v
		}
	}
	var attrs []attribute.KeyValue
	for _, pair := range strings.Split(value, ",") {
		k, v, ok := strings.Cut(pair, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" || strings.HasPrefix(k, "service.") {
			continue
		}
		v, err := url.PathUnescape(strings.TrimSpace(v))
		if err != nil || !utf8.ValidString(k) || !utf8.ValidString(v) {
			continue
		}
		attrs = append(attrs, attribute.String(k, v))
	}
	return attrs
}
