package telemetry_test

import (
	"context"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/telemetry"
)

// The session resource variable is merged with OTEL_RESOURCE_ATTRIBUTES on every signal
// (ynr ADR-006).
func TestTheSessionResourceVariableIsMerged(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "both=otel,otel.only=o")
	tel, finish := setup(t, "YNR_RESOURCE_ATTRIBUTES=ynh.session.id=s1,both=ynr,ynh.label.team=a%2Cb%20c,"+
		"service.name=forged,service.instance.id=forged,service.namespace=forged,"+
		"noequals,=nokey,bad=%zz,notutf8=%ff,${env:YNR_RESOURCE_ATTRIBUTES},ynh.label.last=kept")
	_, span := tel.Tracer().Start(context.Background(), "x")
	span.End()
	tel.RunFinished(context.Background(), "done", "lane", "model", telemetry.Usage{})
	tel.Event(context.Background(), "ynf.step.started")
	d := finish()
	if len(d.Spans) == 0 || len(d.Logs) == 0 || len(d.Points) == 0 {
		t.Fatalf("want every signal: %d spans, %d logs, %d metrics", len(d.Spans), len(d.Logs), len(d.Points))
	}
	want := map[string]string{
		"ynh.session.id": "s1", "both": "otel", "otel.only": "o", "ynh.label.team": "a,b c",
		"ynh.label.last": "kept", "service.name": "ynf", "service.version": "9.9.9",
		"service.namespace": "", "bad": "", "notutf8": "", "noequals": "",
	}
	for _, r := range []struct {
		signal string
		str    func(string) string
	}{{"span", d.Spans[0].Resource.Str}, {"log", d.Logs[0].Resource.Str}} {
		for k, v := range want {
			if got := r.str(k); got != v {
				t.Errorf("%s: %s = %q, want %q", r.signal, k, got, v)
			}
		}
		if len(r.str("service.instance.id")) != 26 {
			t.Errorf("%s: service.instance.id = %q", r.signal, r.str("service.instance.id"))
		}
	}
	// A data point is read without its resource, so look at the line it came on.
	var metrics string
	for _, line := range strings.Split(d.Raw, "\n") {
		if strings.Contains(line, "resourceMetrics") {
			metrics += line
		}
	}
	for _, k := range []string{"ynh.session.id", "otel.only", "ynh.label.last"} {
		if !strings.Contains(metrics, `"key":"`+k+`"`) {
			t.Errorf("metric: no %s in %s", k, metrics)
		}
	}
}
