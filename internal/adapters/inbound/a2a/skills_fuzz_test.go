package a2a

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/claudioed/order-sourcing/internal/adapters/outbound/memory"
	"github.com/claudioed/order-sourcing/internal/application/repository"
	"github.com/claudioed/order-sourcing/internal/application/usecases"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
)

// fzSeed is one stored assignment and what a read of it must show.
type fzSeed struct {
	id, order, node string
	state           assignment.State
}

// fzStore seeds a small, known read side: five assignments of three orders in four states.
func fzStore(tb testing.TB) (Deps, []fzSeed) {
	tb.Helper()
	repo := memory.NewStore().Assignments()
	var seeds []fzSeed
	add := func(id, order string, group int, node string, then func(*assignment.Assignment) error) {
		var best *assignment.Candidate
		if node != "" {
			best = candidate(node)
		}
		a, _, err := assignment.Queue(newAssignment(id, order, group), best, hours(2), now)
		if err == nil {
			err = repo.Save(context.Background(), a)
		}
		if err == nil && then != nil {
			if err = then(a); err == nil {
				err = repo.Save(context.Background(), a)
			}
		}
		if err != nil {
			tb.Fatal(err)
		}
		seeds = append(seeds, fzSeed{id: id, order: order, node: a.CurrentNodeID(), state: a.State()})
	}
	release := func(a *assignment.Assignment) error {
		c, _ := a.Candidate()
		lines := []assignment.Line{{LineNo: 1, CatalogItemID: "cat-1", ListingID: "lst-1", Quantity: 2}}
		_, err := a.Release(&c, lines, assignment.SourcingFacts{CandidateCount: 1}, hours(2))
		return err
	}
	cancel := func(a *assignment.Assignment) error {
		_, err := a.Cancel("customer request", hours(3))
		return err
	}
	add("asg-1", "ord-1", 1, "node-a", nil)
	add("asg-2", "ord-1", 2, "node-b", nil)
	add("asg-3", "ord-2", 1, "node-a", release)
	add("asg-4", "ord-2", 2, "", nil)
	add("asg-5", "ord-3", 1, "node-a", cancel)
	return Deps{Queries: usecases.NewQueries(repo)}, seeds
}

func fzMessage(part *a2a.Part) *a2asrv.ExecutorContext {
	return &a2asrv.ExecutorContext{Message: &a2a.Message{Parts: []*a2a.Part{part}}}
}

var fzStates = []assignment.State{
	assignment.StateQueued, assignment.StateReleased, assignment.StateLocked, assignment.StateShipped,
	assignment.StateDelivered, assignment.StateUnsourceable, assignment.StateCancelled,
}

// FuzzParseSkillRequestText: a text part holding any string never panics the request parser. An
// accepted request names a skill and came from one valid JSON document; a rejected one is a 400
// malformed-request problem with an empty request, never a half-filled one.
func FuzzParseSkillRequestText(f *testing.F) {
	for _, s := range []string{``, `{}`, `{"skill":"find_assignments"}`, `{"skill":"assignment_detail","arguments":{"assignmentId":"asg-1"}}`,
		`{"skill":"x","extra":1}`, `{"skill":"x"} {}`, `{"skill":"x"}}`, `[]`, `null`, `{"skill":null}`, `{"skill":""}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		req, p := parseSkillRequest(fzMessage(a2a.NewTextPart(text)))
		if p != nil {
			if req.Skill != "" || req.Arguments != nil || p.Status != 400 || !strings.HasSuffix(p.Type, "/malformed-request") {
				t.Fatalf("rejected request %q: req=%+v problem=%+v", text, req, p)
			}
			return
		}
		if req.Skill == "" || !json.Valid([]byte(text)) {
			t.Fatalf("accepted %q as %+v", text, req)
		}
	})
}

// FuzzFindAssignmentsSkill: the find_assignments skill answers exactly what the stored data and
// its documented argument rules say. A NUL in a filter is a 400, a limit outside 0..500 or an unknown
// state a 422, anything else the stored assignments that match every given filter, in id order,
// capped at the limit (100 when absent); never a 500.
func FuzzFindAssignmentsSkill(f *testing.F) {
	f.Add("", "", "", 0)
	f.Add("QUEUED", "node-a", "ord-1", 5)
	f.Add("CANCELLED", "", "ord-3", 500)
	f.Add("queued", "", "", 1)
	f.Add("", "", "", 501)
	f.Add("", "", "", -1)
	f.Add("", "node\x00a", "", 1)
	f.Add("UNSOURCEABLE", "", "", 1)
	f.Fuzz(func(t *testing.T, state, node, order string, limit int) {
		deps, seeds := fzStore(t)
		args, err := json.Marshal(map[string]any{"state": state, "nodeId": node, "orderId": order, "limit": limit})
		if err != nil {
			t.Skip()
		}
		data, p := deps.findAssignments(context.Background(), args)
		switch {
		case strings.ContainsRune(state+node+order, 0):
			fzWantProblem(t, p, 400)
		case limit < 0 || limit > repository.MaxLimit, state != "" && !slices.Contains(fzStates, assignment.State(state)):
			fzWantProblem(t, p, 422)
		default:
			if p != nil || data == nil || data.Assignments == nil {
				t.Fatalf("args %s: want a list, got problem %+v", args, p)
			}
			var got []string
			for _, a := range data.Assignments.Assignments {
				got = append(got, a.AssignmentID)
			}
			if want := fzWantIDs(seeds, state, node, order, limit); !slices.Equal(got, want) {
				t.Fatalf("args %s: got %v, want %v", args, got, want)
			}
		}
	})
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

// FuzzAssignmentDetailSkill: assignment_detail returns exactly the stored assignment whose id was
// asked for; a blank id is a 400, a NUL in the id a 404, an unknown id a 404; never a 500.
func FuzzAssignmentDetailSkill(f *testing.F) {
	for _, s := range []string{"asg-1", "asg-5", "", "  ", "ASG-1", " asg-1", "asg-1\x00", "asg-9", "asg-1/../asg-2"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, id string) {
		deps, seeds := fzStore(t)
		args, err := json.Marshal(map[string]any{"assignmentId": id})
		if err != nil {
			t.Skip()
		}
		data, p := deps.assignmentDetail(context.Background(), args)
		known := slices.ContainsFunc(seeds, func(s fzSeed) bool { return s.id == id })
		switch {
		case strings.TrimSpace(id) == "":
			fzWantProblem(t, p, 400)
		case !known:
			fzWantProblem(t, p, 404)
		default:
			if p != nil || data == nil || data.Assignment == nil || data.Assignment.AssignmentID != id {
				t.Fatalf("id %q: got %+v / %+v", id, data, p)
			}
		}
	})
}

// FuzzSkillRawArguments: any argument bytes to either skill never panic and come back as a problem
// with a client status (400/404/422) or as a result, never a 500.
func FuzzSkillRawArguments(f *testing.F) {
	for _, s := range []string{``, `{}`, `{"limit":3}`, `{"state":"QUEUED"}`, `{"assignmentId":"asg-1"}`, `{"limit":"x"}`, `{"limit":1.5}`,
		`{"assignmentId":null}`, `[]`, `null`, `{"nope":1}`, `{"limit":1e400}`, `{}}`, `{"limit":9999}`, `{"state":"nope"}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		deps, _ := fzStore(t)
		ctx := context.Background()
		if data, p := deps.findAssignments(ctx, json.RawMessage(raw)); (data == nil) == (p == nil) || (p != nil && p.Status == 500) {
			t.Fatalf("find_assignments %q: data=%+v problem=%+v", raw, data, p)
		}
		if data, p := deps.assignmentDetail(ctx, json.RawMessage(raw)); (data == nil) == (p == nil) || (p != nil && p.Status == 500) {
			t.Fatalf("assignment_detail %q: data=%+v problem=%+v", raw, data, p)
		}
	})
}

func fzWantProblem(t *testing.T, p *problem, status int) {
	t.Helper()
	if p == nil || p.Status != status {
		t.Fatalf("problem = %+v, want status %d", p, status)
	}
}
