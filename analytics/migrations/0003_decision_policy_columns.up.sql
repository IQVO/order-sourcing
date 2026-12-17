-- order-sourcing analytics read model: the policy columns of a decision
-- (ADR 0020). Additive and nullable.
--
-- policy_version is the sourcing policy version the search read and
-- effective_cost_cents the estimate plus the policy's cross-region surcharge,
-- both optional fields of FulfillmentSourcingDecided (ADR 0014 point 7). They
-- let the regional steering report slice the decisions by policy version.
-- Rows projected before this migration are NULL until the projector's
-- earliest-offset replay upserts them again.
ALTER TABLE sourcing_decisions
    ADD COLUMN policy_version       INTEGER CHECK (policy_version >= 1),
    ADD COLUMN effective_cost_cents BIGINT  CHECK (effective_cost_cents >= 0);

-- The regional report buckets and groups the decisions of a window.
CREATE INDEX idx_sourcing_decisions_destination_region ON sourcing_decisions (destination_region_id, decided_at);
