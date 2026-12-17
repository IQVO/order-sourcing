package mcp

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Agentic Standard v2 (AS-1, docs/adr/0022): every tool this server registers
// declares exactly one authority level in its Meta under authorityMetaKey.
// The levels are the strings L1..L4: L1 reads facts, L2 is a pure
// recommendation, L3 mutates state, L4 is an autonomous write with no human
// gate. This MCP surface is read-only (docs/adr/0006): both tools read stored
// assignments, so only L1 is declared — the repo's unused checker fails on
// dead constants.
const (
	// authorityMetaKey is the tools/list _meta key carrying a tool's level.
	authorityMetaKey = "com.warehouse/authority"
	// authorityL1 reads facts and changes nothing.
	authorityL1 = "L1"
)

// authorityMeta is the Meta a read tool registers to declare its authority
// level (L1). The level is a declaration for callers and reviewers, not
// access control: the surface stays unauthenticated like REST.
func authorityMeta() mcp.Meta { return mcp.Meta{authorityMetaKey: authorityL1} }
