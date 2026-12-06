// Agentic Standard v2 (AS-1): every MCP tool declares exactly one authority
// level. A tool that forgets, or that mutates state while claiming a read
// level, fails the build (docs/adr/0022).
package mcp_test

import (
	"fmt"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// authorityKey is the pinned tools/list _meta key (contracts G2).
const authorityKey = "com.warehouse/authority"

// authorityOf returns the level a tool declares and whether it is a valid
// level string (L1..L4).
func authorityOf(tool *sdk.Tool) (string, bool) {
	level, ok := tool.Meta[authorityKey].(string)
	if !ok {
		return "", false
	}
	switch level {
	case "L1", "L2", "L3", "L4":
		return level, true
	}
	return level, false
}

// authorityViolation returns why tool breaks the authority rule, or "".
// A write tool must be L3 (no ADR grants L4); a read-only tool L1 or L2.
func authorityViolation(tool *sdk.Tool) string {
	level, ok := authorityOf(tool)
	if !ok {
		return fmt.Sprintf("must declare exactly one authority level L1..L4 in Meta[%q], got %v", authorityKey, tool.Meta[authorityKey])
	}
	readOnly := tool.Annotations != nil && tool.Annotations.ReadOnlyHint
	switch {
	case !readOnly && level != "L3":
		return fmt.Sprintf("has ReadOnlyHint=false so it must be L3 (L4 is forbidden here), got %s", level)
	case readOnly && level != "L1" && level != "L2":
		return fmt.Sprintf("is read-only so it must be L1 or L2, got %s", level)
	}
	return ""
}

// TestEveryAgentToolDeclaresAuthority (MCP half; the A2A half lives in the
// a2a package under the same name) lists EVERY registered tool over the real
// in-memory session and asserts exactly one valid level per tool, pinned per
// tool name.
func TestEveryAgentToolDeclaresAuthority(t *testing.T) {
	h := newHarness(t)
	res, err := h.session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	if len(res.Tools) == 0 {
		t.Fatal("no tools registered; the sensor is looking at nothing")
	}
	want := map[string]string{
		"get_assignment":   "L1",
		"list_assignments": "L1",
	}
	seen := map[string]bool{}
	for _, tool := range res.Tools {
		if v := authorityViolation(tool); v != "" {
			t.Errorf("tool %q %s", tool.Name, v)
		}
		wantLevel, known := want[tool.Name]
		if !known {
			t.Errorf("unexpected tool %q on the registry", tool.Name)
			continue
		}
		if level, _ := authorityOf(tool); level != wantLevel {
			t.Errorf("tool %q authority = %q, want %q", tool.Name, level, wantLevel)
		}
		seen[tool.Name] = true
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("tool %q missing from the registry", name)
		}
	}
}

// TestToolAuthoritySensorFailsOnBadTools proves the sensor can fail.
func TestToolAuthoritySensorFailsOnBadTools(t *testing.T) {
	read := &sdk.ToolAnnotations{ReadOnlyHint: true}
	write := &sdk.ToolAnnotations{ReadOnlyHint: false}
	cases := []struct {
		name  string
		ann   *sdk.ToolAnnotations
		level any
		bad   bool
	}{
		{"read L1", read, "L1", false},
		{"read L2", read, "L2", false},
		{"write L3", write, "L3", false},
		{"missing", read, nil, true},
		{"not a string", read, 1, true},
		{"unknown level", read, "L5", true},
		{"read L3", read, "L3", true},
		{"write L1", write, "L1", true},
		{"write L4", write, "L4", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := &sdk.Tool{Name: "x_y", Annotations: tc.ann}
			if tc.level != nil {
				tool.Meta = sdk.Meta{authorityKey: tc.level}
			}
			if got := authorityViolation(tool) != ""; got != tc.bad {
				t.Fatalf("violation=%v, want %v", got, tc.bad)
			}
		})
	}
}
