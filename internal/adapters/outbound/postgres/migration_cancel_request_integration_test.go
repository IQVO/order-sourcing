//go:build integration

package postgres_test

import (
	"context"
	"testing"

	"github.com/claudioed/order-sourcing/internal/adapters/outbound/postgres"
	"github.com/claudioed/order-sourcing/internal/testing/pgtest"
)

// cancelRequestMigration is the migration 0008 of ADR 0023.
const cancelRequestMigration = 8

// TestMigration0008AddsTheCancelRequestColumns: a row written before 0008
// reads back with no cancel request (empty reason, NULL instant, not
// answered), the new columns store and 0008 goes down.
func TestMigration0008AddsTheCancelRequestColumns(t *testing.T) {
	url := pgtest.URL(t)
	if err := postgres.MigrateTo(url, cancelRequestMigration-1); err != nil {
		t.Fatalf("down to %d: %v", cancelRequestMigration-1, err)
	}
	run, _, closeOld := openAt(t, url)
	if err := run(`INSERT INTO assignments (assignment_id, order_id, group_no, destination_postal_prefix, promise_id, tier,
		deliver_by_latest, lines, state, version, queued_at, updated_at)
		VALUES ('asg-old', 'ord-1', 1, '30301', 'prm-1', 'STANDARD', now(), '[]', 'QUEUED', 1, now(), now())`); err != nil {
		t.Fatalf("a row before 0008: %v", err)
	}
	if err := run(`SELECT cancel_requested_at FROM assignments`); err == nil {
		t.Fatal("the columns must not exist before 0008")
	}
	closeOld()
	if err := postgres.MigrateTo(url, cancelRequestMigration); err != nil {
		t.Fatalf("up to %d: %v", cancelRequestMigration, err)
	}
	pool, err := postgres.NewPool(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var reason string
	var atIsNull, answered bool
	if err := pool.QueryRow(context.Background(), `SELECT cancel_request_reason, cancel_requested_at IS NULL, cancel_answered
		FROM assignments WHERE assignment_id = 'asg-old'`).Scan(&reason, &atIsNull, &answered); err != nil {
		t.Fatal(err)
	}
	if reason != "" || !atIsNull || answered {
		t.Fatalf("old row = %q %v %v, want no cancel request", reason, atIsNull, answered)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE assignments SET cancel_request_reason = 'X', cancel_requested_at = now(), cancel_answered = true`); err != nil {
		t.Fatalf("the new columns store: %v", err)
	}
	pool.Close()
	if err := postgres.MigrateTo(url, cancelRequestMigration-1); err != nil {
		t.Fatalf("0008 down: %v", err)
	}
	if err := postgres.MigrateTo(url, latestMigration); err != nil {
		t.Fatalf("back up: %v", err)
	}
}
