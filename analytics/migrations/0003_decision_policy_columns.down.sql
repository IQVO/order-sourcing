DROP INDEX IF EXISTS idx_sourcing_decisions_destination_region;
ALTER TABLE sourcing_decisions
    DROP COLUMN IF EXISTS effective_cost_cents,
    DROP COLUMN IF EXISTS policy_version;
