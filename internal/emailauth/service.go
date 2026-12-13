package emailauth

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/Avi-0009/InstantWicket-backend/utils"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

var (
	errInvalid   = errors.New("authentication request invalid")
	errThrottled = errors.New("authentication request throttled")
)

type Service struct {
	db        *sqlx.DB
	cfg       Config
	mail      Mailer
	queue     chan job
	now       func() time.Time
	dummyHash string
}

type job struct {
	ID   string
	Mail Mail
}

func New(ctx context.Context, db *sqlx.DB, cfg Config, mailer Mailer) (*Service, error) {
	if db == nil || mailer == nil || len(cfg.Key) < 32 || cfg.Expiry <= cfg.Cooldown ||
		cfg.Expiry > 10*time.Minute || cfg.Cooldown < time.Minute || cfg.MaxAttempts < 1 || cfg.MaxAttempts > 5 {
		return nil, errors.New("invalid email authentication configuration")
	}
	dummyPassword, _, err := secret()
	if err != nil {
		return nil, err
	}
	hash, err := utils.HashPassword(dummyPassword)
	if err != nil {
		return nil, err
	}
	cfg.Key = append([]byte(nil), cfg.Key...)
	service := &Service{db: db, cfg: cfg, mail: mailer, queue: make(chan job, 24), now: time.Now, dummyHash: hash}
	go service.run(ctx)
	return service, nil
}

func (s *Service) run(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	var suspendedUntil time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			timeout, cancel := context.WithTimeout(ctx, 10*time.Second)
			if err := s.prune(timeout); err != nil {
				log.Print("email auth cleanup failed")
			}
			cancel()
		case work := <-s.queue:
			if time.Now().Before(suspendedUntil) {
				continue
			}
			timeout, cancel := context.WithTimeout(ctx, 7*time.Second)
			if work.ID != "" {
				var active bool
				err := s.db.GetContext(timeout, &active, `SELECT EXISTS(
					SELECT 1 FROM auth_challenges c WHERE c.id = $1 AND c.expires_at > now()
					AND c.invalidated_at IS NULL AND c.consumed_at IS NULL
					AND c.purpose IN ('registration', 'recovery') AND c.enrollment_id IS NULL
					AND (c.user_id IS NULL OR EXISTS(SELECT 1 FROM users u WHERE u.id = c.user_id
					 AND u.auth_version = c.account_version AND u.archived_at IS NULL
					 AND (c.purpose <> 'recovery' OR u.email = c.recipient)))
				)`, work.ID)
				if err != nil || !active {
					if err != nil && ctx.Err() == nil {
						logAuthFailure("email challenge delivery eligibility check", err)
					}
					cancel()
					continue
				}
			}
			err := s.mail.Send(timeout, work.Mail)
			cancel()
			var retry RetryAfter
			switch {
			case errors.As(err, &retry):
				suspendedUntil = time.Now().Add(retry.Delay)
				log.Print("transactional mail provider throttled sending")
			case err != nil:
				log.Print("transactional mail acceptance unconfirmed")
			}
		}
	}
}

func logAuthFailure(operation string, err error) {
	var dbErr *pgconn.PgError
	if errors.As(err, &dbErr) {
		log.Printf("%s failed (SQLSTATE %s)", operation, dbErr.Code)
		return
	}
	log.Printf("%s failed", operation)
}

func (s *Service) enqueue(work job) {
	select {
	case s.queue <- work:
	default:
		log.Print("transactional mail queue full")
	}
}

func (s *Service) prune(ctx context.Context) error {
	return s.inTx(ctx, func(tx *sqlx.Tx) error {
		for _, statement := range []string{
			`DELETE FROM auth_challenges WHERE expires_at < now() - interval '1 day'
			 AND (grant_expires_at IS NULL OR grant_expires_at < now())`,
			"DELETE FROM auth_enrollments WHERE expires_at < now() - interval '1 day'",
			"DELETE FROM auth_rate_limits WHERE window_until < now() - interval '1 day'",
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) inTx(ctx context.Context, work func(*sqlx.Tx) error) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type limit struct {
	key    string
	max    int
	window time.Duration
}

func (s *Service) allow(ctx context.Context, tx *sqlx.Tx, now time.Time, limits ...limit) (bool, error) {
	for _, item := range limits {
		key := keyed(s.cfg.Key, "rate", item.key)
		var hits int
		err := tx.GetContext(ctx, &hits, `INSERT INTO auth_rate_limits(bucket,hits,window_until)
			VALUES ($1,1,$3) ON CONFLICT (bucket) DO UPDATE SET
				hits = CASE WHEN auth_rate_limits.window_until <= $2 THEN 1 ELSE auth_rate_limits.hits + 1 END,
				window_until = CASE WHEN auth_rate_limits.window_until <= $2 THEN $3 ELSE auth_rate_limits.window_until END
			WHERE auth_rate_limits.window_until <= $2 OR auth_rate_limits.hits < $4 RETURNING hits`,
			key, now, now.Add(item.window), item.max)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

type account struct {
	ID       string     `db:"id"`
	Name     string     `db:"name"`
	Phone    string     `db:"phone_no"`
	Password string     `db:"password"`
	Email    *string    `db:"email"`
	Verified *time.Time `db:"email_verified_at"`
	Version  int64      `db:"auth_version"`
}

const accountCols = "id, name, phone_no, COALESCE(password, '') AS password, email, email_verified_at, auth_version"

func lockAccount(ctx context.Context, tx *sqlx.Tx, id string) (account, error) {
	var a account
	err := tx.GetContext(ctx, &a, "SELECT "+accountCols+" FROM users WHERE id = $1 AND archived_at IS NULL FOR UPDATE", id)
	return a, err
}

type Viewer struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Phone           string     `json:"phone_no"`
	Email           *string    `json:"email"`
	EmailVerifiedAt *time.Time `json:"email_verified_at"`
}

func viewer(a account) Viewer { return Viewer{a.ID, a.Name, a.Phone, a.Email, a.Verified} }

type Session struct {
	User  Viewer `json:"user"`
	Token string `json:"token"`
}

func createSession(ctx context.Context, tx *sqlx.Tx, a account) (*Session, error) {
	var id string
	err := tx.GetContext(ctx, &id, `INSERT INTO user_sessions(user_id, expires_at, auth_version)
		VALUES ($1, now() + interval '7 days', $2) RETURNING id`, a.ID, a.Version)
	if err != nil {
		return nil, err
	}
	token, err := utils.GenerateToken(a.ID, id)
	if err != nil {
		return nil, err
	}
	return &Session{User: viewer(a), Token: token}, nil
}

func (s *Service) login(ctx context.Context, identifier, password, ip string) (*Session, error) {
	identifier = strings.TrimSpace(identifier)
	if len(identifier) > 254 {
		identifier = ""
	}
	key, field := identifier, "phone_no"
	if !legacyDigits.MatchString(identifier) {
		key, field = normalizeEmail(identifier), "lower(email)"
	}
	var a account
	found := false
	allowed := false
	err := s.inTx(ctx, func(tx *sqlx.Tx) error {
		now := s.now()
		ok, err := s.allow(ctx, tx, now, limit{"login:ip:" + ip, 40, 15 * time.Minute},
			limit{"login:id:" + key, 10, 15 * time.Minute})
		if err != nil || !ok {
			return err
		}
		err = tx.GetContext(ctx, &a, "SELECT "+accountCols+" FROM users WHERE "+field+" = $1 AND archived_at IS NULL", key)
		if errors.Is(err, sql.ErrNoRows) {
			// Commit the requester and identifier budgets for misses too.
			// The dummy password check below keeps the rejection path uniform.
			allowed = true
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		allowed, err = s.allow(ctx, tx, now, limit{"login:account:" + a.ID, 10, 15 * time.Minute})
		return err
	})
	if err != nil {
		return nil, err
	}
	if !allowed || len(password) > 72 {
		return nil, errInvalid
	}

	hash := s.dummyHash
	if found && len(a.Password) == 60 && len(a.Password) >= 4 && a.Password[:4] == "$2a$" {
		hash = a.Password
	} else if found && len(a.Password) == 60 && (a.Password[:4] == "$2b$" || a.Password[:4] == "$2y$") {
		hash = a.Password
	} else {
		found = false
	}
	if !utils.CheckPassword(hash, password) || !found {
		return nil, errInvalid
	}

	var session *Session
	err = s.inTx(ctx, func(tx *sqlx.Tx) error {
		current, err := lockAccount(ctx, tx, a.ID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (current.Password != a.Password || current.Version != a.Version || current.Verified == nil)) {
			return errInvalid
		}
		if err != nil {
			return err
		}
		session, err = createSession(ctx, tx, current)
		return err
	})
	return session, err
}
