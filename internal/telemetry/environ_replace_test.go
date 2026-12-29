package telemetry

import (
	"context"
	"slices"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestEnvironReplacesInheritedTraceKeepsOthers(t *testing.T) {
	tid, _ := trace.TraceIDFromHex("0af7651916cd43dd8448eb211c80319c")
	sid, _ := trace.SpanIDFromHex("b7ad6b7169203331")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: trace.FlagsSampled,
	}))

	in := []string{"A=1", "TRACEPARENT=old", "B=2", "TRACESTATE=old", "C=3"}
	orig := slices.Clone(in)

	got := Environ(ctx, in)

	want := []string{"A=1", "B=2", "C=3", "TRACEPARENT=00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"}
	if !slices.Equal(got, want) {
		t.Errorf("Environ() = %v, want %v", got, want)
	}
	if !slices.Equal(in, orig) {
		t.Errorf("Environ() modified its input: %v, want %v", in, orig)
	}
}

func TestEnvironWithoutTraceReturnsInputUnchanged(t *testing.T) {
	in := []string{"A=1", "TRACEPARENT=old"}
	got := Environ(context.Background(), in)
	if !slices.Equal(got, []string{"A=1", "TRACEPARENT=old"}) {
		t.Errorf("Environ() = %v, want input unchanged", got)
	}
}
