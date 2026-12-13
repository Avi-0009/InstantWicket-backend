package emailauth

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Avi-0009/InstantWicket-backend/utils"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

type ChallengeResponse struct {
	ID        string `json:"challenge_id"`
	Token     string `json:"challenge_token"`
	ExpiresIn int    `json:"expires_in"`
	ResendIn  int    `json:"resend_in"`
	Message   string `json:"message"`
}

type challenge struct {
	ID      string  `db:"id"`
	Scope   []byte  `db:"scope_hash"`
	Purpose string  `db:"purpose"`
	UserID  *string `db:"user_id"`

	AccountVersion *int64     `db:"account_version"`
	Recipient      string     `db:"recipient"`
	Name           *string    `db:"registration_name"`
	Phone          *string    `db:"registration_phone"`
	Password       *string    `db:"registration_hash"`
	Digest         []byte     `db:"otp_digest"`
	Created        time.Time  `db:"created_at"`
	Expires        time.Time  `db:"expires_at"`
	Resend         time.Time  `db:"resend_at"`
	Failures       int        `db:"failed_attempts"`
	Maximum        int        `db:"max_attempts"`
	Consumed       *time.Time `db:"consumed_at"`
	Invalidated    *time.Time `db:"invalidated_at"`
	GrantExpiry    *time.Time `db:"grant_expires_at"`
	GrantUsed      *time.Time `db:"grant_consumed_at"`
}

const challengeCols = `id, scope_hash, purpose, user_id, account_version, recipient,
	registration_name, registration_phone, registration_hash, otp_digest, created_at, expires_at,
	resend_at, failed_attempts, max_attempts, consumed_at, invalidated_at, grant_expires_at, grant_consumed_at`

func (s *Service) challengeResponse() (ChallengeResponse, []byte, error) {
	id, err := randomID()
	if err != nil {
		return ChallengeResponse{}, nil, err
	}
	token, digest, err := secret()
	return ChallengeResponse{id, token, int(s.cfg.Expiry.Seconds()), int(s.cfg.Cooldown.Seconds()),
		"If eligible, you will receive a verification code by email."}, digest, err
}

func (s *Service) otpDigest(c challenge, otp string) []byte {
	id, version := "", ""
	if c.UserID != nil {
		id = *c.UserID
	}
	if c.AccountVersion != nil {
		version = strconv.FormatInt(*c.AccountVersion, 10)
	}
	return keyed(s.cfg.Key, "otp", c.ID, c.Purpose, c.Recipient, id, version, string(c.Scope), otp)
}

func (s *Service) persistChallenge(ctx context.Context, tx *sqlx.Tx, c challenge, now time.Time) (*job, error) {
	allowed, err := s.allow(ctx, tx, now, limit{"send:global:hour", 30, time.Hour}, limit{"send:global:day", 120, 24 * time.Hour})
	if err != nil || !allowed {
		return nil, err
	}
	code, err := mintOTP()
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO auth_challenges(
			id, scope_hash, purpose, user_id, account_version, recipient,
			registration_name, registration_phone, registration_hash, otp_digest, created_at, expires_at, resend_at, max_attempts)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		c.ID, c.Scope, c.Purpose, c.UserID, c.AccountVersion, c.Recipient, c.Name,
		c.Phone, c.Password, s.otpDigest(c, code), now, now.Add(s.cfg.Expiry), now.Add(s.cfg.Cooldown), s.cfg.MaxAttempts)
	if err != nil {
		return nil, err
	}
	return &job{c.ID, Mail{c.Recipient, c.Purpose, code, int(s.cfg.Expiry.Minutes())}}, nil
}

func (s *Service) sendLimits(ctx context.Context, tx *sqlx.Tx, now time.Time, c challenge, ip string) (bool, error) {
	limits := []limit{
		{"send:ip:" + ip, 12, time.Hour},
		{"send:recipient:" + c.Recipient, 3, time.Hour},
		{"send:recipient:cooldown:" + c.Recipient, 1, s.cfg.Cooldown},
	}
	if c.UserID != nil {
		limits = append(limits, limit{"send:account:" + *c.UserID, 3, time.Hour},
			limit{"send:account:cooldown:" + *c.UserID, 1, s.cfg.Cooldown})
	}
	if c.Phone != nil {
		limits = append(limits, limit{"send:phone:" + *c.Phone, 3, time.Hour},
			limit{"send:phone:cooldown:" + *c.Phone, 1, s.cfg.Cooldown})
	}
	return s.allow(ctx, tx, now, limits...)
}

func (s *Service) startRegistration(ctx context.Context, name, phone, email, password, ip string) (ChallengeResponse, error) {
	name = strings.TrimSpace(name)
	phone, email = normalizePhone(phone), normalizeEmail(email)
	if name == "" || utf8.RuneCountInString(name) > 60 || len(name) > 240 || phone == "" || email == "" ||
		!validNewPassword(password) || strings.ContainsAny(name, "\r\n\x00") {
		return ChallengeResponse{}, errInvalid
	}
	response, scope, err := s.challengeResponse()
	if err != nil {
		return response, err
	}
	row := challenge{ID: response.ID, Scope: scope, Purpose: registration, Recipient: email, Name: &name, Phone: &phone}
	var work *job
	err = s.inTx(ctx, func(tx *sqlx.Tx) error {
		now := s.now()
		ok, err := s.allow(ctx, tx, now, limit{"register:ip:" + ip, 16, time.Hour})
		if err != nil || !ok {
			return err
		}
		ok, err = s.sendLimits(ctx, tx, now, row, ip)
		if err != nil || !ok {
			return err
		}
		// Hash both new and conflicting candidate registrations to reduce timing differences.
		hash, err := utils.HashPassword(password)
		if err != nil {
			return err
		}
		row.Password = &hash
		var exists bool
		if err := tx.GetContext(ctx, &exists, `SELECT EXISTS(SELECT 1 FROM users WHERE
			(phone_no = $1 AND archived_at IS NULL) OR lower(email) = $2)`, phone, email); err != nil || exists {
			return err
		}
		work, err = s.persistChallenge(ctx, tx, row, now)
		return err
	})
	if err == nil && work != nil {
		s.enqueue(*work)
	}
	return response, err
}

func (s *Service) startRecovery(ctx context.Context, email, ip string) (ChallengeResponse, error) {
	email = normalizeEmail(email)
	response, scope, err := s.challengeResponse()
	if err != nil {
		return response, err
	}
	var work *job
	err = s.inTx(ctx, func(tx *sqlx.Tx) error {
		now := s.now()
		ok, err := s.allow(ctx, tx, now, limit{"recover:ip:" + ip, 16, time.Hour})
		if err != nil || !ok || email == "" {
			return err
		}
		var a account
		err = tx.GetContext(ctx, &a, "SELECT "+accountCols+" FROM users WHERE lower(email)=$1 AND email_verified_at IS NOT NULL AND archived_at IS NULL", email)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		row := challenge{ID: response.ID, Scope: scope, Purpose: recovery, Recipient: email}
		if err == nil {
			row.UserID, row.AccountVersion = &a.ID, &a.Version
		}
		ok, err = s.sendLimits(ctx, tx, now, row, ip)
		if err != nil || !ok || row.UserID == nil {
			return err
		}
		work, err = s.persistChallenge(ctx, tx, row, now)
		return err
	})
	if err == nil && work != nil {
		s.enqueue(*work)
	}
	return response, err
}

func lockChallenge(ctx context.Context, tx *sqlx.Tx, id string, hash []byte) (challenge, error) {
	var row challenge
	err := tx.GetContext(ctx, &row, "SELECT "+challengeCols+" FROM auth_challenges WHERE id=$1 AND scope_hash=$2 FOR UPDATE", id, hash)
	return row, err
}

func eligibleChallengeAccount(ctx context.Context, tx *sqlx.Tx, row challenge) (account, bool, error) {
	if row.Purpose == registration {
		return account{}, true, nil
	}
	if row.Purpose != recovery || row.UserID == nil || row.AccountVersion == nil {
		return account{}, false, nil
	}
	a, err := lockAccount(ctx, tx, *row.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		return a, false, nil
	}
	if err != nil {
		return a, false, err
	}
	return a, a.Version == *row.AccountVersion && a.Verified != nil && a.Email != nil && *a.Email == row.Recipient, nil
}

func (s *Service) resend(ctx context.Context, id, token, ip string) (ChallengeResponse, error) {
	scope := tokenHash(token)
	if !uuidPattern.MatchString(id) || scope == nil {
		return ChallengeResponse{}, errInvalid
	}
	response, _, err := s.challengeResponse()
	if err != nil {
		return response, err
	}
	response.Token = token
	var work *job
	var throttled bool
	err = s.inTx(ctx, func(tx *sqlx.Tx) error {
		now := s.now()
		ok, err := s.allow(ctx, tx, now, limit{"resend:ip:" + ip, 16, time.Hour})
		if err != nil || !ok {
			return err
		}
		row, err := lockChallenge(ctx, tx, id, scope)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if (row.Purpose != registration && row.Purpose != recovery) || row.Consumed != nil || row.Invalidated != nil || !row.Expires.After(now) {
			return nil
		}
		if now.Before(row.Resend) || row.Failures >= row.Maximum {
			throttled = true
			return nil
		}
		_, eligible, err := eligibleChallengeAccount(ctx, tx, row)
		if err != nil || !eligible {
			return err
		}
		ok, err = s.sendLimits(ctx, tx, now, row, ip)
		if err != nil || !ok {
			throttled = !ok
			return err
		}
		row.ID = response.ID
		work, err = s.persistChallenge(ctx, tx, row, now)
		if err != nil {
			return err
		}
		if work == nil {
			throttled = true
			return nil
		}
		_, err = tx.ExecContext(ctx, "UPDATE auth_challenges SET invalidated_at=$2 WHERE id=$1", id, now)
		return err
	})
	if err == nil && throttled {
		return response, errThrottled
	}
	if err == nil && work != nil {
		s.enqueue(*work)
	}
	return response, err
}

type VerifyResponse struct {
	Session   *Session `json:"session,omitempty"`
	Grant     string   `json:"reset_grant,omitempty"`
	ExpiresIn int      `json:"expires_in,omitempty"`
}

func (s *Service) verify(ctx context.Context, id, token, purpose, code, ip string) (VerifyResponse, error) {
	scope := tokenHash(token)
	if !uuidPattern.MatchString(id) || scope == nil ||
		(purpose != registration && purpose != recovery) {
		return VerifyResponse{}, errInvalid
	}
	var result VerifyResponse
	err := s.inTx(ctx, func(tx *sqlx.Tx) error {
		now := s.now()
		ok, err := s.allow(ctx, tx, now, limit{"verify:ip:" + ip, 50, time.Hour})
		if err != nil || !ok {
			return err
		}
		row, err := lockChallenge(ctx, tx, id, scope)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.Purpose != purpose || row.Consumed != nil || row.Invalidated != nil ||
			!row.Expires.After(now) || row.Failures >= row.Maximum {
			return nil
		}
		limits := []limit{{"verify:recipient:" + row.Recipient, 5, time.Hour}}
		if row.UserID != nil {
			limits = append(limits, limit{"verify:account:" + *row.UserID, 5, time.Hour})
		}
		ok, err = s.allow(ctx, tx, now, limits...)
		if err != nil || !ok {
			return err
		}
		if !otpPattern.MatchString(code) || !hmac.Equal(s.otpDigest(row, code), row.Digest) {
			_, err = tx.ExecContext(ctx, "UPDATE auth_challenges SET failed_attempts=failed_attempts+1 WHERE id=$1", id)
			return err
		}
		a, eligible, err := eligibleChallengeAccount(ctx, tx, row)
		if err != nil || !eligible {
			return err
		}
		switch purpose {
		case registration:
			err = tx.GetContext(ctx, &a, `INSERT INTO users (name,phone_no,password,email,email_verified_at)
				VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING RETURNING `+accountCols,
				*row.Name, *row.Phone, *row.Password, row.Recipient, now)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO player_stats (user_id, batting_style, bowling_style)
				VALUES ($1, 'Right Handed', 'Right Arm Fast')`, a.ID); err != nil {
				return err
			}
		case recovery:
			grant, hash, err := secret()
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "UPDATE auth_challenges SET consumed_at=$2, grant_hash=$3, grant_expires_at=$4 WHERE id=$1",
				id, now, hash, now.Add(5*time.Minute))
			if err == nil {
				result = VerifyResponse{Grant: grant, ExpiresIn: 300}
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE auth_challenges SET consumed_at=$2 WHERE id=$1", id, now); err != nil {
			return err
		}
		result.Session, err = createSession(ctx, tx, a)
		return err
	})
	var pgErr *pgconn.PgError
	if errors.Is(err, sql.ErrNoRows) || (errors.As(err, &pgErr) && pgErr.Code == "23505") {
		return VerifyResponse{}, errInvalid
	}
	if err == nil && result.Session == nil && result.Grant == "" {
		err = errInvalid
	}
	return result, err
}

func (s *Service) reset(ctx context.Context, grant, password, ip string) error {
	hash := tokenHash(grant)
	if hash == nil || !validNewPassword(password) {
		return errInvalid
	}
	var confirmed *Mail
	ok := false
	err := s.inTx(ctx, func(tx *sqlx.Tx) error {
		now := s.now()
		limited, err := s.allow(ctx, tx, now, limit{"reset:ip:" + ip, 15, time.Hour})
		if err != nil || !limited {
			return err
		}
		var row challenge
		err = tx.GetContext(ctx, &row, "SELECT "+challengeCols+" FROM auth_challenges WHERE purpose='recovery' AND grant_hash=$1 FOR UPDATE", hash)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.Consumed == nil || row.GrantUsed != nil || row.GrantExpiry == nil || !row.GrantExpiry.After(now) {
			return nil
		}
		a, eligible, err := eligibleChallengeAccount(ctx, tx, row)
		if err != nil || !eligible {
			return err
		}
		passwordHash, err := utils.HashPassword(password)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE users SET password=$2, auth_version=auth_version+1,
			password_changed_at=$3, updated_at=now() WHERE id=$1`, a.ID, passwordHash, now); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE user_sessions SET archived_at=now() WHERE user_id=$1 AND archived_at IS NULL", a.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE auth_challenges SET grant_consumed_at=$2 WHERE id=$1", row.ID, now); err != nil {
			return err
		}
		available, err := s.allow(ctx, tx, now, limit{"send:global:hour", 30, time.Hour}, limit{"send:global:day", 120, 24 * time.Hour})
		if err != nil {
			return err
		}
		if available {
			confirmed = &Mail{Recipient: row.Recipient, Purpose: "password_changed"}
		}
		ok = true
		return nil
	})
	if err == nil && !ok {
		return errInvalid
	}
	if err == nil && confirmed != nil {
		s.enqueue(job{Mail: *confirmed})
	}
	return err
}
