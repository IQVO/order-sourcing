package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

const tracerName = "github.com/claudioed/order-sourcing/internal/adapters/inbound/mcp"

// unknownTool names the span of a call to a tool this server does not have, so
// a client-chosen name never reaches telemetry.
const unknownTool = "unknown"

// traceToolCalls is the receiving middleware giving every tools/call one span,
// including calls the SDK refuses. A failed call marks the span; the error text
// is never recorded, because it can quote the arguments.
func traceToolCalls(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		name := unknownTool
		if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && knownTool(params.Name) {
			name = params.Name
		}
		ctx, span := otel.Tracer(tracerName).Start(ctx, "mcp.tool "+name)
		defer span.End()
		span.SetAttributes(attribute.String("mcp.tool.name", name))

		result, err := next(ctx, method, req)
		if call, ok := result.(*mcp.CallToolResult); err != nil || (ok && call != nil && call.IsError) {
			span.SetStatus(codes.Error, "tool call failed")
		}
		return result, err
	}
}

func knownTool(name string) bool {
	return name == toolListAssignments || name == toolGetAssignment
}
