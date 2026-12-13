DROP TABLE match_creation_requests;
ALTER TABLE matches DROP CONSTRAINT matches_result_guard,
    DROP COLUMN result_margin, DROP COLUMN result_type;
DROP TABLE scoring_retirement_events;
ALTER TABLE innings DROP CONSTRAINT innings_completion_reason_check;
-- Schema-12 servers recognize these closures as manual. The archived match status is retained.
UPDATE innings SET completion_reason='manual' WHERE completion_reason IN ('abandoned','retired_hurt');
ALTER TABLE innings ADD CONSTRAINT innings_completion_reason_check CHECK
 (completion_reason IN ('manual','transition','match_completed','overs_limit','target_reached','all_out'));

ALTER TABLE balls DROP COLUMN no_ball_extra_type;
