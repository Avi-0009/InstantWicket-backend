-- Version 13 adds match creation receipts and explicit results without backfilling history.
ALTER TABLE matches
    ADD COLUMN result_type text,
    ADD COLUMN result_margin integer,
    ADD CONSTRAINT matches_result_guard CHECK ((
        (result_type IS NULL AND result_margin IS NULL) OR
        (result_type IN ('runs', 'wickets') AND winner_team_id IS NOT NULL AND result_margin > 0) OR
        (result_type IN ('tie', 'no_result') AND winner_team_id IS NULL AND result_margin IS NULL)
    ) IS TRUE);

CREATE TABLE match_creation_requests (
    creator_id uuid NOT NULL REFERENCES users(id),
    request_id uuid NOT NULL,
    payload_hash bytea NOT NULL CHECK (octet_length(payload_hash) = 32),
    match_id uuid REFERENCES matches(id) ON DELETE CASCADE,
    PRIMARY KEY (creator_id, request_id)
);

ALTER TABLE innings DROP CONSTRAINT innings_completion_reason_check;
ALTER TABLE innings ADD CONSTRAINT innings_completion_reason_check CHECK
 (completion_reason IN ('manual','transition','match_completed','overs_limit','target_reached','all_out','abandoned','retired_hurt'));
CREATE TABLE scoring_retirement_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    innings_id uuid NOT NULL REFERENCES innings(id) ON DELETE CASCADE,
    player_id uuid NOT NULL REFERENCES player_stats(id),
    is_retired boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX scoring_retirement_events_innings ON scoring_retirement_events(innings_id,id DESC);

ALTER TABLE balls ADD COLUMN no_ball_extra_type text CHECK (
    no_ball_extra_type IS NULL OR
    (extra_type = 'no_ball' AND no_ball_extra_type IN ('bye','leg_bye') AND extras >= 2 AND runs_from_bat = 0) IS TRUE
);
