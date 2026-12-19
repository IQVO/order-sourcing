package assignment

import (
	"sort"
	"testing"
)

// modelCoverage counts, across one rapid.Check run, which actions of a model-based test ran and which
// model states were reached ("test your generators", Hughes section 4): a model test that never reaches
// the interesting states passes without testing anything. A nil *modelCoverage counts nothing, so the
// plain property and its coverage twin share one harness (runPbtModel, an explicit step loop).
type modelCoverage struct {
	declared map[string]bool
	actions  map[string]int
	states   map[string]int
}

func newModelCoverage() *modelCoverage {
	return &modelCoverage{declared: map[string]bool{}, actions: map[string]int{}, states: map[string]int{}}
}

// declare names an action that must run at least once.
func (c *modelCoverage) declare(name string) {
	if c != nil {
		c.declared[name] = true
	}
}

// ran records one run of the named action (explicit-loop harnesses call it directly).
func (c *modelCoverage) ran(name string) {
	if c != nil {
		c.declared[name] = true
		c.actions[name]++
	}
}

// reached records the state labels the model is in.
func (c *modelCoverage) reached(state func() []string) {
	if c == nil {
		return
	}
	for _, s := range state() {
		c.states[s]++
	}
}

// require fails unless every declared action ran and every state in states was reached.
func (c *modelCoverage) require(t *testing.T, states ...string) {
	t.Helper()
	var missing []string
	for name := range c.declared {
		if c.actions[name] == 0 {
			missing = append(missing, "action "+name)
		}
	}
	for _, s := range states {
		if c.states[s] == 0 {
			missing = append(missing, "state "+s)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("generator never reached %v (actions %v, states %v)", missing, c.actions, c.states)
	}
}
