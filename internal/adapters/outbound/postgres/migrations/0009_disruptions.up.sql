-- ADR 0027: the local copy of node-topology's disruptions. An ended row is kept
-- so that a late forecast can not revive it; it may hold no span.
CREATE TABLE rm_disruptions (
    disruption_id text        PRIMARY KEY,
    revision      int         NOT NULL DEFAULT 0,
    node_ids      text[]      NOT NULL DEFAULT '{}',
    lane_ids      text[]      NOT NULL DEFAULT '{}',
    region_ids    text[]      NOT NULL DEFAULT '{}',
    starts_at     timestamptz NULL,
    ends_at       timestamptz NULL,
    ended         boolean     NOT NULL DEFAULT false
);

CREATE INDEX rm_disruptions_active_idx ON rm_disruptions (ends_at) WHERE NOT ended;
