//go:build integration

package analyticsstore_test

import (
	"testing"
	"time"

	"github.com/claudioed/order-sourcing/internal/adapters/outbound/analyticsstore"
	"github.com/claudioed/order-sourcing/internal/analytics/report"
)

// The same regional contract as the in-memory twin, on real Postgres.
func TestPostgresStoreRegionalContract(t *testing.T) {
	runRegionalContract(t, func(t *testing.T) store {
		pool, _ := migratedPool(t)
		return struct {
			*analyticsstore.Projection
			*analyticsstore.Reader
		}{analyticsstore.NewProjection(pool), analyticsstore.NewReader(pool)}
	})
}

// Migration 0003 adds the two nullable policy columns; the projector fills them
// and an absent field stays NULL (ADR 0020).
func TestDecisionPolicyColumnsAreFilledOrNull(t *testing.T) {
	pool, _ := migratedPool(t)
	sd := &seeder{t: t, s: struct {
		*analyticsstore.Projection
		*analyticsstore.Reader
	}{analyticsstore.NewProjection(pool), analyticsstore.NewReader(pool)}}
	at := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	sd.rdecided(rd{assignment: "a1", order: "o1", node: "n1", region: "south", at: at, policy: ip(3), cost: cents(100), effective: cents(1315)})
	sd.rdecided(rd{assignment: "a2", order: "o2", node: "n1", region: "south", at: at})
	var v1, v2 *int
	var e1 *int64
	if err := pool.QueryRow(ctx, `SELECT policy_version, effective_cost_cents FROM sourcing_decisions WHERE assignment_id='a1'`).Scan(&v1, &e1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT policy_version FROM sourcing_decisions WHERE assignment_id='a2'`).Scan(&v2); err != nil {
		t.Fatal(err)
	}
	if v1 == nil || *v1 != 3 || e1 == nil || *e1 != 1315 || v2 != nil {
		t.Fatalf("policy_version a1=%v a2=%v effective=%v", v1, v2, e1)
	}
	if _, err := pool.Exec(ctx, `UPDATE sourcing_decisions SET policy_version = 0 WHERE assignment_id='a2'`); err == nil {
		t.Fatal("policy_version 0 must violate the CHECK (asyncapi minimum 1)")
	}
}

var _ report.Reader = (*analyticsstore.Reader)(nil)
