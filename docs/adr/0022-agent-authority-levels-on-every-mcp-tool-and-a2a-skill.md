# ADR 0022: Agent authority levels on every MCP tool and A2A skill (AS-1)

## Status

Accepted (2026-12-06). Applies the fleet Agentic Standard v2 rule AS-1 (warehouse-docs
`docs/architecture/agentic-standard.md`, `agentic-coordination.md`) to the read-only MCP server
of ADR 0006 and the read-only A2A agent of ADR 0009. Neither surface changes: no tool or skill is
added, removed, widened or narrowed; only a declaration is added.

## Context

The fleet capability graph (warehouse-docs `docs/architecture/agent-capability-graph.json`) lists
every MCP tool and A2A skill with the authority level it declares. All four agent routes of this
context were listed as `unclassified`: the MCP tools `get_assignment` and `list_assignments` and the
A2A skills `assignment_detail` and `find_assignments`. AS-1 asks every agent-facing route to declare
exactly one level:

- **L1** reads facts and changes nothing.
- **L2** is a read-only recommendation or proposal: `readOnlyHint` true, raises no event.
- **L3** changes state (behind an idempotency key); the caller is accountable.
- **L4** is an autonomous write with no human gate; no ADR of this context grants it.

## Decision

Every MCP tool carries `_meta` `{"com.warehouse/authority": "L<n>"}` on `tools/list`, and every A2A
skill on the Agent Card carries the tag `authority:L<n>`.

| Surface | Route | Level | Why |
| --- | --- | --- | --- |
| MCP | `list_assignments` | L1 | `usecases.Queries.ListAssignments`, the same read as `GET /assignments`; `readOnlyHint` true |
| MCP | `get_assignment` | L1 | `usecases.Queries.GetAssignment`, the same read as `GET /assignments/{id}`; `readOnlyHint` true |
| A2A | `find_assignments` | L1 | the same `ListAssignments` read; tagged `read` |
| A2A | `assignment_detail` | L1 | the same `GetAssignment` read; tagged `read` |

There is no L2 and no L3 route. The `candidate` an assignment carries is the node and path the
sourcing search already chose and stored on the aggregate, returned as a fact; no tool or skill
computes a fresh recommendation, so none is L2. The one write the context exposes to callers,
`POST /assignments/{id}/reoptimisations`, stays REST-only (ADR 0006, ADR 0009), so none is L3.
Both MCP tools already declared `readOnlyHint` true; no hint changes.

Because only L1 is in use, `internal/adapters/inbound/mcp/authority.go` declares only
`authorityMetaKey`, `authorityL1` and a no-argument `authorityMeta()`; a new level constant
arrives with the first tool that needs it (the unused and unparam linters refuse dead ones).

The level is a declaration for callers, reviewers and the catalogue, not access control: the
surfaces stay unauthenticated, as REST is.

## Consequences

- `TestEveryAgentToolDeclaresAuthority` (MCP half, `internal/adapters/inbound/mcp/authority_fitness_test.go`)
  lists the tools over the real in-memory session and fails when a tool declares no level, an
  unknown level, a level other than the pinned one, a read level while `readOnlyHint` is false, or
  a write level while it is true. `TestToolAuthoritySensorFailsOnBadTools` proves the sensor fails.
- The A2A half (`internal/adapters/inbound/a2a/authority_test.go`, same test name) asserts exactly
  one `authority:L<n>` tag per skill, `write` skills at L3 and read skills at L1 or L2;
  `TestSkillAuthoritySensorFailsOnBadSkills` proves it fails.
- `testdata/tool_registry.golden.json` pins the `_meta` block, so a level change is a reviewed
  golden diff.
- A future write tool or skill must be L3 and needs its own ADR (an amendment of ADR 0006 / 0009);
  L4 needs an ADR that grants it.
