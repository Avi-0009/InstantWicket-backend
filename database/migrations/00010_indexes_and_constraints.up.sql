-- Session lookups happen on every authenticated request. The middleware
-- filters on id + archived_at + expires_at; the PK covers id, this covers the
-- bulk-revoke path and expiry sweeps.
CREATE INDEX IF NOT EXISTS idx_user_sessions_user_active
    ON user_sessions (user_id)
    WHERE archived_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_user_sessions_expires_at
    ON user_sessions (expires_at)
    WHERE archived_at IS NULL;

-- UndoLastBall and the live scoreboard both read the most recent deliveries of
-- an innings. Without this they sort the whole innings every poll.
CREATE INDEX IF NOT EXISTS idx_balls_innings_recent
    ON balls (innings_id, created_at DESC, over_number DESC, ball_number DESC);

-- Scoring updates player_match_stats by (match_id, team_id, player_id) on
-- every ball; the existing index only covered (match_id, player_id).
CREATE INDEX IF NOT EXISTS idx_player_match_stats_match_team_player
    ON player_match_stats (match_id, team_id, player_id);

-- balls.fielder_id had no index, so deleting a player_stats row required a
-- sequential scan to check the foreign key.
CREATE INDEX IF NOT EXISTS idx_balls_fielder
    ON balls (fielder_id);

-- The list endpoint always orders by created_at DESC, optionally filtered by
-- status.
CREATE INDEX IF NOT EXISTS idx_matches_status_created_at
    ON matches (status, created_at DESC);

-- Guard the scoring maths at the storage layer, so a bug in a handler cannot
-- leave an innings with negative figures.
ALTER TABLE innings
    ADD CONSTRAINT innings_non_negative CHECK (
        total_runs >= 0 AND total_wickets >= 0
        AND total_extras >= 0 AND legal_balls >= 0
    );

ALTER TABLE live_match_stats
    ADD CONSTRAINT live_match_stats_non_negative CHECK (
        current_score >= 0 AND wickets >= 0 AND legal_balls >= 0
        AND partnership_runs >= 0 AND partnership_balls >= 0
    );

ALTER TABLE balls
    ADD CONSTRAINT balls_runs_sane CHECK (
        runs_from_bat >= 0 AND runs_from_bat <= 6 AND extras >= 0
    );

-- A match cannot be played against itself.
ALTER TABLE matches
    ADD CONSTRAINT matches_distinct_teams CHECK (team_a_id <> team_b_id);
