package mcp_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/claudioed/order-sourcing/internal/application/repository"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
)

// fzSeed is one stored assignment and what a read of it must show.
type fzSeed struct {
	id, order, node string
	state           assignment.State
}

// fzHarness seeds a small, known read side: five assignments of three orders in four states.
func fzHarness(t *testing.T) (*harness, []fzSeed) {
	t.Helper()
	h := newHarness(t)
	ctx := context.Background()
	h.saveQueued(t, "asg-1", "ord-1", 1)
	h.saveQueued(t, "asg-2", "ord-1", 2)
	h.saveReleased(t, "asg-3", "ord-2", 1)
	a, _, err := assignment.Queue(newAssignment("asg-4", "ord-2", 2), nil, hours(2), now)
	must(t, err)
	must(t, h.repo.Save(ctx, a))
	h.saveQueued(t, "asg-5", "ord-3", 1)
	c, err := h.repo.Get(ctx, "asg-5")
	must(t, err)
	_, err = c.Cancel("customer request", hours(3))
	must(t, err)
	must(t, h.repo.Save(ctx, c))
	return h, []fzSeed{
		{"asg-1", "ord-1", "node-a", assignment.StateQueued},
		{"asg-2", "ord-1", "node-a", assignment.StateQueued},
		{"asg-3", "ord-2", "node-a", assignment.StateReleased},
		{"asg-4", "ord-2", "", assignment.StateUnsourceable},
		{"asg-5", "ord-3", "", assignment.StateCancelled},
	}
}

var fzStates = []assignment.State{
	assignment.StateQueued, assignment.StateReleased, assignment.StateLocked, assignment.StateShipped,
	assignment.StateDelivered, assignment.StateUnsourceable, assignment.StateCancelled,
}

// callTool calls a tool and fails only on a transport or protocol error.
func fzCall(t *testing.T, s *sdk.ClientSession, name string, args map[string]any) *sdk.CallToolResult {
	t.Helper()
	res, err := s.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s %v: transport/protocol error: %v", name, args, err)
	}
	return res
}

// FuzzListAssignmentsArguments: list_assignments fails exactly when the state is unknown or the limit is
// outside 0..500 (validation-failed); otherwise it returns the stored assignments that match every
// given filter, in id order, capped at the limit (100 when absent). Never a transport error, never an
// internal-error. A NUL in a filter is not refused by this adapter (REST and A2A do refuse it); with
// the in-memory store it simply matches nothing, so the oracle skips it (see PBT.md).
func FuzzListAssignmentsArguments(f *testing.F) {
	f.Add("", "", "", 0)
	f.Add("QUEUED", "node-a", "ord-1", 1)
	f.Add("CANCELLED", "", "ord-3", 500)
	f.Add("queued", "", "", 3)
	f.Add("", "", "", 501)
	f.Add("", "", "", -1)
	f.Add("RELEASED", "node-a", "", 100)
	f.Fuzz(func(t *testing.T, state, node, order string, limit int) {
		if strings.ContainsRune(state+node+order, 0) {
			t.Skip("NUL in a filter: not refused by this adapter (documented in PBT.md)")
		}
		h, seeds := fzHarness(t)
		args := fzListArgs(state, node, order, limit)
		res := fzCall(t, h.session, "list_assignments", args)
		if (state != "" && !slices.Contains(fzStates, assignment.State(state))) || limit < 0 || limit > repository.MaxLimit {
			if !res.IsError || !strings.HasPrefix(text(res), "validation-failed: ") {
				t.Fatalf("args %v: want validation-failed, got error=%v %q", args, res.IsError, text(res))
			}
			return
		}
		if res.IsError {
			t.Fatalf("args %v: unexpected tool error %q", args, text(res))
		}
		var got []string
		for _, a := range h.ok(t, "list_assignments", args)["assignments"].([]any) {
			got = append(got, a.(map[string]any)["assignmentId"].(string))
		}
		if want := fzWantIDs(seeds, state, node, order, limit); !slices.Equal(got, want) {
			t.Fatalf("args %v: got %v, want %v", args, got, want)
		}
	})
}

// fzListArgs is the tool arguments of a list call: only the filters that were given.
func fzListArgs(state, node, order string, limit int) map[string]any {
	args := map[string]any{}
	for k, v := range map[string]string{"state": state, "nodeId": node, "orderId": order} {
		if v != "" {
			args[k] = v
		}
	}
	if limit != 0 {
		args["limit"] = limit
	}
	return args
}

// fzWantIDs is the stored assignments that match every given filter, in id order, capped at limit.
func fzWantIDs(seeds []fzSeed, state, node, order string, limit int) []string {
	var want []string
	for _, s := range seeds {
		if (state == "" || string(s.state) == state) && (node == "" || s.node == node) && (order == "" || s.order == order) {
			want = append(want, s.id)
		}
	}
	if limit > 0 && len(want) > limit {
		want = want[:limit]
	}
	return want
}

// FuzzGetAssignmentID: get_assignment returns exactly the stored assignment whose id was asked for,
// and a not-found tool error for every other string; never a transport error and never a panic.
func FuzzGetAssignmentID(f *testing.F) {
	for _, s := range []string{"asg-1", "asg-5", "", " ", "ASG-1", " asg-1", "asg-9", "asg-1/../asg-2", "asg-1\n"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, id string) {
		if strings.ContainsRune(id, 0) {
			t.Skip("NUL in the id: not refused by this adapter (documented in PBT.md)")
		}
		h, seeds := fzHarness(t)
		res := fzCall(t, h.session, "get_assignment", map[string]any{"assignmentId": id})
		if !slices.ContainsFunc(seeds, func(s fzSeed) bool { return s.id == id }) {
			if !res.IsError || !strings.HasPrefix(text(res), "not-found: ") {
				t.Fatalf("id %q: want not-found, got error=%v %q", id, res.IsError, text(res))
			}
			return
		}
		if res.IsError {
			t.Fatalf("id %q: unexpected tool error %q", id, text(res))
		}
		if got := h.ok(t, "get_assignment", map[string]any{"assignmentId": id})["assignmentId"]; got != id {
			t.Fatalf("id %q: got assignment %v", id, got)
		}
	})
}

// FuzzToolCallRawArguments: any JSON arguments to any tool name never panic the server and never
// poison the session: a well-formed call afterwards still succeeds.
func FuzzToolCallRawArguments(f *testing.F) {
	for _, s := range []string{`{}`, `{"limit":3}`, `{"assignmentId":"asg-1"}`, `{"limit":"x"}`, `{"limit":1.5}`, `{"state":null}`, `[]`, `null`, `{"nope":1}`, `7`} {
		f.Add("list_assignments", []byte(s))
		f.Add("get_assignment", []byte(s))
	}
	f.Add("write_assignment", []byte(`{}`))
	f.Fuzz(func(t *testing.T, name string, raw []byte) {
		h, _ := fzHarness(t)
		// A protocol error (bad params, unknown tool) is a legitimate answer here; a panic or a hung or
		// dead session is not.
		_, _ = h.session.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: rawJSON(raw)})
		if res := fzCall(t, h.session, "get_assignment", map[string]any{"assignmentId": "asg-1"}); res.IsError {
			t.Fatalf("session poisoned after %s %q: %q", name, raw, text(res))
		}
	})
}

// rawJSON passes arbitrary bytes as the tool arguments (the SDK marshals a json.RawMessage as is).
type rawJSON []byte

func (r rawJSON) MarshalJSON() ([]byte, error) {
	if len(r) == 0 {
		return []byte("null"), nil
	}
	return r, nil
}
