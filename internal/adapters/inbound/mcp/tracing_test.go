package mcp_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// One span per tool call, errors marked, neither a client-chosen tool name nor
// an argument on it.
func TestToolCallsEmitBoundedSpans(t *testing.T) {
	previous := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	recorder := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))

	h := newHarness(t)
	const secret = "jane.doe@example.com"
	for _, params := range []*sdk.CallToolParams{
		{Name: "list_assignments", Arguments: map[string]any{}},
		{Name: "get_assignment", Arguments: map[string]any{"assignmentId": secret}},
		{Name: secret},
	} {
		_, _ = h.session.CallTool(context.Background(), params)
	}

	var got []string
	for _, s := range recorder.Ended() {
		got = append(got, fmt.Sprintf("%s=%v", s.Name(), s.Status().Code == codes.Error))
		dump := fmt.Sprint(s.Name(), s.Status().Description, s.Attributes(), s.Events())
		if strings.Contains(dump, secret) {
			t.Errorf("span carries client text: %s", dump)
		}
	}
	want := "mcp.tool list_assignments=false mcp.tool get_assignment=true mcp.tool unknown=true"
	if strings.Join(got, " ") != want {
		t.Fatalf("spans = %q, want %q", got, want)
	}
}
