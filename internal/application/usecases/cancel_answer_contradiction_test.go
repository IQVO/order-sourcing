package usecases_test

import (
	"context"
	"slices"
	"testing"

	"github.com/claudioed/order-sourcing/internal/application/ports"
	"github.com/claudioed/order-sourcing/internal/application/usecases"
)

// recordedCancelAnswers records the vendor cancel answers that contradict the
// group's state.
type recordedCancelAnswers struct{ answers []string }

func (r *recordedCancelAnswers) ContradictingCancelAnswer(_ context.Context, answer string) {
	r.answers = append(r.answers, answer)
}

var _ ports.CancelAnswerMetrics = (*recordedCancelAnswers)(nil)

func TestVendorCancelOfACommittedGroupIsCounted(t *testing.T) {
	e, id := handshakeEnv(t)
	m := &recordedCancelAnswers{}
	e.deps.CancelAnswerMetrics = m
	e.cancel("evt-1")
	_, err := usecases.NewLockAssignment(e.deps).Execute(context.Background(), usecases.LockAssignmentCommand{AssignmentID: id, ReleaseNo: 1, AcceptedAt: h(1)})
	e.must(err)
	e.must(e.answer("evt-2", id, 1, false))
	if len(m.answers) != 0 {
		t.Fatalf("a refusal of a locked group agrees with it, counted %v", m.answers)
	}
	e.must(e.answer("evt-3", id, 1, true))
	if !slices.Equal(m.answers, []string{"GRANTED"}) {
		t.Fatalf("a vendor cancel of a locked group: counted %v, want [GRANTED]", m.answers)
	}
}

func TestVendorRefusalOfACancelledGroupIsCounted(t *testing.T) {
	e, id := handshakeEnv(t)
	m := &recordedCancelAnswers{}
	e.deps.CancelAnswerMetrics = m
	e.deps.CancelHandshake = false
	e.cancel("evt-1")
	e.must(e.answer("evt-2", id, 1, true))
	if len(m.answers) != 0 {
		t.Fatalf("a vendor cancel of a cancelled group agrees with it, counted %v", m.answers)
	}
	e.must(e.answer("evt-3", id, 1, false))
	if !slices.Equal(m.answers, []string{"REFUSED"}) {
		t.Fatalf("a refusal of a cancelled group: counted %v, want [REFUSED]", m.answers)
	}
}

func TestVendorCancelAnswerForAReleasedGroupIsNotCounted(t *testing.T) {
	for _, granted := range []bool{true, false} {
		e, id := handshakeEnv(t)
		m := &recordedCancelAnswers{}
		e.deps.CancelAnswerMetrics = m
		e.must(e.answer("evt-2", id, 1, granted))
		e.cancel("evt-3")
		e.must(e.answer("evt-4", id, 1, granted))
		if len(m.answers) != 0 {
			t.Fatalf("granted=%v: counted %v, want none", granted, m.answers)
		}
	}
}
