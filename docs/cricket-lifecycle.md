# Cricket lifecycle and local playing conditions

InstantWicket records limited-overs matches. T10, T20 and ODI set 10, 20 or 50 overs in the setup wizard. Custom matches use 1–50 overs. These presets set the over limit only. They do not apply tournament powerplays or competition-specific bowling quotas.

## Setup and authority

- Each squad has 2–20 distinct players, or 1–20 with solo batting. Squad sizes can differ. Each side needs a possible legal opening combination with an opposing bowler who is not at the crease.
- Overlap requires the common-player option. The same underlying player gets one row per team. Common players cannot captain a side under the app's existing local rule. Each side can assign at most one captain and one wicketkeeper.
- The authenticated account is the host. The optional umpire is an active registered account. Guest profiles can play and cannot umpire. Name search is paginated. Exact phone matching requires authentication, and picker responses only contain masked phone text.
- New clients attach a UUID to each intended match creation. Replaying the same payload returns the same fixture. A different payload with the same host/request pair returns HTTP 409. Creation without an ID remains available for older clients.
- Only the host and nominated umpire can mutate scoring. Scoring operations lock the same match row. The live console also submits the last recorded delivery sequence and refreshes on conflict, including conflicts between illegal deliveries at the same legal-ball position.

## Innings, deliveries and retirement

- The toss determines the first batting side when the toss was recorded. For a historical fixture without toss information, the server verifies the chosen sides. No first-innings target is accepted. The second innings reverses the sides and derives its target from the first innings total plus one.
- The backend checks team-specific batting eligibility, dismissal state, active assignments and opposing bowling and fielding membership. A common player cannot occupy an opposing role while at the crease. Vacant positions can be filled by selecting eligible players before recording the next delivery.
- Six legal deliveries complete an over. Wides and no-balls do not take a legal slot. Rotate the striker for odd completed runs, including batting runs off a no-ball. Swap again at the end of a completed over. Solo batting keeps the remaining batter on strike. If another eligible bowler is available, choose someone other than the previous bowler. Small squads can reuse the only eligible bowler.
- Boundaries are distinct from all-run fours and sixes when the client explicitly classifies the delivery. Legacy deliveries without classification retain their recorded convention. The built-in no-ball penalty and batting runs or supplemental byes/leg-byes are kept distinct. A bowler is charged the no-ball penalty but not the supplemental byes or leg-byes.
- A no-ball carries a free hit into the next legal delivery, including through intervening wides. Wide dismissals can include stumped, hit wicket, run out and obstructing the field. A no-ball or free hit supports run out and obstructing the field. The bowler receives credit for bowled, caught, caught and bowled, LBW, stumped and hit wicket when permitted. The server will reject a dismissal submitted on a delivery whose completed runs reach the chase target. Record that winning score as a scoring delivery.
- Retiring hurt is a separate event with no legal ball and no wicket. Return makes the player eligible for a future vacancy. If retirement left too few eligible batters and no later innings has begun, a permitted return can reopen that innings. Retirement and return are recorded separately from the delivery ledger. Undo will not cross a later retirement event and restore stale assignments.
- The standard side is all out when fewer than two eligible players remain. A solo side is all out when nobody remains. An innings ends on all out, its legal-ball limit, a successful chase, or an explicit close. If no opposing bowler is available with the active batters, the UI displays the conflict. It does not suggest bowling with someone already at the crease.

## Final results and statistics

- Finalization requires two closed innings. It stores a winner and a runs/wickets margin, or an explicit tie. An early manual close of an unsuccessful chase requires an explicit abandonment rather than awarding the defending side a win. Abandonment leaves the scorecard visible and records no result or career rollup.
- The optional player-of-the-match award must belong to the fixture squad. Finalization and career updates are atomic and retries cannot add counters twice. A common player counts once for participation and receives neither a win nor a loss when on both squads. Their batting, bowling and fielding figures still follow their separate team rows. Ties add no wins or losses.
- Batting appearances in new finalized matches include players recorded at the crease, even without a legal ball faced. A zero-run dismissal counts as a duck. Golden ducks use the existing one-legal-ball convention. A player who bowls only wides or no-balls still records a bowling appearance. Batting strike rate continues to use the app's existing legal-balls-faced convention. Bowling economy uses runs charged to the bowler per six legal balls. Maidens are completed six-legal-ball overs with zero runs charged to the bowler.
- Historical matches and career totals are preserved. Version 13 does not infer missing dismissal data, recalculate old totals, or assign a result to a match that lacks evidence. The legacy result display retains its fallback for completed matches with recorded totals. A database-wide historical discrepancy report would require a separately approved analysis of actual historical records.

## Scope boundaries

DLS, super overs, tournament-specific playing conditions, timed out, pre-delivery run outs, multiple assisting fielders, penalty runs, and overthrow sequences with different crossing and credited-run counts are outside the supported contract. The retirement action models a player retiring hurt and does not score a retired-out dismissal. There is no automatic award ranking.

See the [MCC Laws of Cricket](https://www.lords.org/mcc/the-laws-of-cricket) for the underlying laws. Free-hit behaviour and the solo/common-player rules above are application playing conditions.
