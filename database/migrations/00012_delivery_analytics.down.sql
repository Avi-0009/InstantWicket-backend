DROP TABLE scoring_delivery_undos;
DROP TABLE scoring_delivery_requests;
ALTER TABLE innings DROP COLUMN completion_reason, DROP COLUMN delivery_tracking;
DROP INDEX balls_innings_delivery_seq_idx;
ALTER TABLE balls DROP COLUMN delivery_seq, DROP COLUMN boundary_runs, DROP COLUMN recorded_free_hit, DROP COLUMN credited_bowler_wicket, DROP COLUMN score_after,
    DROP COLUMN wickets_after, DROP COLUMN legal_balls_after;
