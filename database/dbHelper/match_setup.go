package dbHelper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Avi-0009/InstantWicket-backend/database"
	"github.com/Avi-0009/InstantWicket-backend/models"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jmoiron/sqlx"
)

var ErrMatchSetup = errors.New("invalid match setup")
var ErrCreateRequestConflict = errors.New("match request ID is already used for a different setup")
var guestPhonePattern = regexp.MustCompile("^[0-9]{10}$")

func setupError(message string) error { return fmt.Errorf("%w: %s", ErrMatchSetup, message) }

func CreateMatchFromSetup(ctx context.Context, input models.StartLiveMatchRequest, host string) (matchID string, err error) {
	input.TeamAName, input.TeamBName = strings.TrimSpace(input.TeamAName), strings.TrimSpace(input.TeamBName)
	if input.TeamAName == "" || input.TeamBName == "" || strings.EqualFold(input.TeamAName, input.TeamBName) {
		return "", setupError("enter two different team names")
	}
	err = database.WithTransaction(ctx, func(tx *sqlx.Tx) error {
		if input.RequestID != "" {
			requestID := input.RequestID
			input.RequestID = ""
			payload, err := json.Marshal(input)
			if err != nil {
				return err
			}
			digest := sha256.Sum256(payload)
			result, err := tx.ExecContext(ctx, "INSERT INTO match_creation_requests(creator_id,request_id,payload_hash) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", host, requestID, digest[:])
			if err != nil {
				return err
			}
			affected, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if affected == 0 {
				var stored []byte
				if err = tx.QueryRowxContext(ctx, "SELECT payload_hash,match_id FROM match_creation_requests WHERE creator_id=$1 AND request_id=$2", host, requestID).Scan(&stored, &matchID); err != nil {
					return err
				}
				if !bytes.Equal(stored, digest[:]) {
					return ErrCreateRequestConflict
				}
				return nil
			}
			input.RequestID = requestID
		}
		if input.UmpireID != "" {
			var umpire pgtype.UUID
			if err := umpire.Scan(input.UmpireID); err != nil || !umpire.Valid {
				return setupError("select a registered umpire")
			}
			var eligible bool
			if err := tx.GetContext(ctx, &eligible, "SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND archived_at IS NULL AND COALESCE(password,'') NOT IN ('','guest_account'))", input.UmpireID); err != nil {
				return err
			}
			if !eligible {
				return setupError("select an active registered umpire")
			}
		}
		a, b := input.TeamAPlayers, input.TeamBPlayers
		if err := resolveSquads(ctx, tx, input, a, b); err != nil {
			return err
		}
		teamA, err := CreateTeam(tx, input.TeamAName, host)
		if err != nil {
			return err
		}
		teamB, err := CreateTeam(tx, input.TeamBName, host)
		if err != nil {
			return err
		}
		tossWinner := teamA
		if input.TossWinner == "B" {
			tossWinner = teamB
		}
		matchID, err = CreateMatch(tx, models.CreateMatch{
			TeamAID: teamA, TeamBID: teamB, TossWinnerTeamID: tossWinner, TossDecision: input.TossDecision,
			AllowCommonPlayer: input.AllowCommonPlayer, AllowSoloBatting: input.AllowSoloBatting,
			OversLimit: input.OversLimit, UmpireID: input.UmpireID,
		}, a, b, host)
		if err != nil {
			return err
		}
		if input.RequestID != "" {
			_, err = tx.ExecContext(ctx, "UPDATE match_creation_requests SET match_id=$3 WHERE creator_id=$1 AND request_id=$2", host, input.RequestID, matchID)
		}
		return err
	})
	return matchID, err
}

func resolveSquads(ctx context.Context, tx *sqlx.Tx, input models.StartLiveMatchRequest, a, b []models.MatchPlayerInput) error {
	min := 2
	if input.AllowSoloBatting {
		min = 1
	}
	if len(a) < min || len(b) < min || len(a) > 20 || len(b) > 20 {
		return setupError(fmt.Sprintf("each squad needs %d to 20 players", min))
	}
	all := make([]string, 0, len(a)+len(b))
	sets := []map[string]bool{{}, {}}
	for side, squad := range [][]models.MatchPlayerInput{a, b} {
		captains, keepers := 0, 0
		for i := range squad {
			player := &squad[i]
			if player.ID == "" {
				player.Name = strings.TrimSpace(player.Name)
				if player.Name == "" || !guestPhonePattern.MatchString(player.PhoneNo) {
					return setupError("select a player or enter a guest with a valid name and phone")
				}
				id, err := addGuest(ctx, tx, player.Name, player.PhoneNo)
				if errors.Is(err, sql.ErrNoRows) {
					return setupError("select an existing player through search")
				}
				if err != nil {
					return err
				}
				player.ID = id
			}
			var id pgtype.UUID
			if err := id.Scan(player.ID); err != nil || !id.Valid {
				return setupError("invalid player ID")
			}
			normalized, err := id.Value()
			if err != nil {
				return err
			}
			player.ID = normalized.(string)
			if sets[side][player.ID] {
				return setupError("a player can appear only once per squad")
			}
			sets[side][player.ID] = true
			all = append(all, player.ID)
			if player.IsCaptain {
				captains++
			}
			if player.IsWicketKeeper {
				keepers++
			}
		}
		if captains > 1 || keepers > 1 {
			return setupError("choose at most one captain and one wicketkeeper per squad")
		}
	}
	var actual int
	if err := tx.GetContext(ctx, &actual, `SELECT count(*) FROM player_stats p JOIN users u ON u.id=p.user_id
   WHERE p.id=ANY($1::uuid[]) AND p.archived_at IS NULL AND u.archived_at IS NULL`, all); err != nil {
		return err
	}
	unique := len(sets[0])
	for id := range sets[1] {
		if !sets[0][id] {
			unique++
		}
	}
	if actual != unique {
		return setupError("a selected player is no longer available")
	}
	for side, squad := range [][]models.MatchPlayerInput{a, b} {
		for i := range squad {
			player := &squad[i]
			shared := sets[1-side][player.ID]
			if shared && !input.AllowCommonPlayer {
				return setupError("enable common players before assigning someone to both squads")
			}
			if player.IsCommonPlayer && !shared {
				return setupError("a common player must be assigned to both squads")
			}
			if shared && player.IsCaptain {
				return setupError("a common player cannot be captain")
			}
			player.IsCommonPlayer = shared
		}
		playable := false
		for bowler := range sets[1-side] {
			batters := len(squad)
			if sets[side][bowler] {
				batters--
			}
			if batters >= min {
				playable = true
				break
			}
		}
		if !playable {
			return setupError("each innings needs an opposing bowler and enough distinct batters")
		}
	}
	return nil
}
