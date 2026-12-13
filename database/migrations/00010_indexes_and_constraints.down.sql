ALTER TABLE matches DROP CONSTRAINT IF EXISTS matches_distinct_teams;
ALTER TABLE balls DROP CONSTRAINT IF EXISTS balls_runs_sane;
ALTER TABLE live_match_stats DROP CONSTRAINT IF EXISTS live_match_stats_non_negative;
ALTER TABLE innings DROP CONSTRAINT IF EXISTS innings_non_negative;

DROP INDEX IF EXISTS idx_matches_status_created_at;
DROP INDEX IF EXISTS idx_balls_fielder;
DROP INDEX IF EXISTS idx_player_match_stats_match_team_player;
DROP INDEX IF EXISTS idx_balls_innings_recent;
DROP INDEX IF EXISTS idx_user_sessions_expires_at;
DROP INDEX IF EXISTS idx_user_sessions_user_active;
