# Delivery history and analytics

## Public reads

- `GET /v1/scoring/analytics/:match_id` returns innings in recorded order, official summary totals and metadata, score and wicket points, overs, scoring components, observed partnerships and dismissals. Only a complete record has absolute delivery-derived rates and fall-of-wicket scores. Missing absolute totals are null. The response includes up to 1,500 delivery-derived points per innings. A larger innings is marked partial.
- `GET /v1/scoring/deliveries/:match_id?innings_id=<uuid>&limit=36&before=<cursor>` returns recorded deliveries newest first. Pass the last response's `next_before` to continue. The cursor is exclusive and `null` signals the end. The maximum page size is 100. Older deliveries can omit batting boundary, free hit, or score-after fields if those facts were never recorded.
- `GET /v1/scoring/live/:match_id` additionally returns innings state, current and previous delivery identity, latest classification and the next free-hit state when known.
- `GET /v1/player_stats/:player_id/matches` returns one summary per match, including on shared teams. Match summaries include the number of recorded dismissals, fours and sixes. Recognition comes from the recorded player-of-the-match field.

Public responses use cricket player IDs and display names. Request hashes, user credentials and contact details are excluded.

## Scoring and recovery

A new scoring client sends a UUID as `request_id` on `POST /v1/scoring/ball`. The response has a receipt with the stable delivery ID and sequence. The same request and payload return the original receipt, even if the delivery was undone. A conflicting payload returns 409. Explicit `boundary_runs` is 4, 6 or zero for a recorded non-boundary. Omission preserves compatibility with legacy clients and leaves the classification unknown for a four or six off the bat.

A scorer can check the receipt with `GET /v1/scoring/innings/:innings_id/requests/:request_id`. A 404 means that a committed receipt is unavailable at the time of the read. The UI permits an explicit resubmission with the same request ID. Legacy clients without request IDs retain legal-position conflict protection. Durable protection for those older clients depends on upgrading them.

An innings moves to completed when it is manually ended, reaches the over limit or target, or loses its available batters under the match's solo batting rule. An eligible undo restores the current innings and records an internal audit entry. The analytical endpoints read active deliveries, so undone events stop contributing. Match finalization and per-match career rollup occur in the same transaction.

## Cricket calculations and coverage

- Legal-ball count and delivery order are independent. Wides and no-balls use the upcoming legal slot and can repeat that slot.
- Batting average is runs per dismissal. Strike rate is runs per 100 balls faced. InstantWicket's existing scoring convention credits balls faced on legal deliveries. History charts use recorded match figures where the scorecard does not split performance by innings.
- Bowling average and strike rate divide by credited bowler wickets. Run outs, retired hurt and obstructing the field are excluded from new credited wickets. Economy divides runs conceded times six by legal balls. A zero denominator is unavailable.
- The over rate uses the legal-ball count. Required rate uses remaining target runs and the legal deliveries left in the recorded chase limit. It ends when the chase reaches its target or runs out of deliveries.
- New innings are marked complete only when active deliveries reconcile with recorded totals and legal positions. Older records show observed delivery figures, scorecard-only data, or no data. Legacy fours and sixes without a boundary classification are kept separate in match breakdowns. Historical aggregate career counters retain the source scorecard conventions.
- Partnership figures use recorded batter pairs, contributions and extras. A change without a recorded dismissal is labeled as a pair change. Historical snapshots can only describe the available portions of an innings.

## Migration and release

Apply the chain from production version 9 in order. Version 10 is the existing statistics and index migration. Version 11 is the unchanged AUTH-03 schema migration. Version 12 adds delivery metadata, the durable receipt table and undo history. The integrated release runs with `AUTH_EMAIL_ENABLED=false`. It leaves the legacy login flow active and the original password-reset route contained. Approval for the version-11 schema step and testing of the full chain are required before publishing the staged release.

Use the sanitized candidate and immutable image publication. Preserve the backend source repository locally. Use a database backup and a previously tested forward-only rollback image that includes migrations through version 12 and preserves the disabled password-reset handler.
