-- Keep existing ball UUIDs. The sequence breaks ties independently of legal deliveries.
CREATE SEQUENCE ball_delivery_seq AS bigint;
ALTER TABLE balls ADD COLUMN delivery_seq bigint;
WITH numbered AS (
    SELECT id, row_number() OVER (
        ORDER BY innings_id, over_number, ball_number, created_at NULLS LAST, id
    ) AS seq
    FROM balls
)
UPDATE balls b SET delivery_seq = numbered.seq FROM numbered WHERE b.id = numbered.id;
SELECT setval('ball_delivery_seq', COALESCE(MAX(delivery_seq), 0) + 1, false) FROM balls;
ALTER TABLE balls ALTER COLUMN delivery_seq SET DEFAULT nextval('ball_delivery_seq'),
    ALTER COLUMN delivery_seq SET NOT NULL,
    ADD COLUMN boundary_runs smallint CHECK (boundary_runs IN (0, 4, 6)),
    ADD COLUMN recorded_free_hit boolean,
    ADD COLUMN credited_bowler_wicket boolean,
    ADD COLUMN score_after integer CHECK (score_after >= 0),
    ADD COLUMN wickets_after integer CHECK (wickets_after >= 0),
    ADD COLUMN legal_balls_after integer CHECK (legal_balls_after >= 0);
ALTER SEQUENCE ball_delivery_seq OWNED BY balls.delivery_seq;
CREATE UNIQUE INDEX balls_innings_delivery_seq_idx ON balls (innings_id, delivery_seq);

ALTER TABLE innings ADD COLUMN delivery_tracking boolean NOT NULL DEFAULT false,
    ADD COLUMN completion_reason text CHECK (completion_reason IN ('manual', 'transition', 'match_completed', 'overs_limit', 'target_reached', 'all_out'));

CREATE TABLE scoring_delivery_requests (
    request_id uuid PRIMARY KEY,
    innings_id uuid NOT NULL REFERENCES innings(id),
    payload_hash bytea NOT NULL,
    delivery_id uuid,
    delivery_seq bigint,
    undone_at timestamptz
);
CREATE UNIQUE INDEX scoring_requests_delivery_idx ON scoring_delivery_requests (delivery_id);
CREATE TABLE scoring_delivery_undos (
    delivery_id uuid PRIMARY KEY,
    innings_id uuid NOT NULL REFERENCES innings(id),
    delivery_seq bigint NOT NULL,
    delivery jsonb NOT NULL,
    undone_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
