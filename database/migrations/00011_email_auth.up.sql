BEGIN;

ALTER TABLE users
    ADD COLUMN email text,
    ADD COLUMN email_verified_at timestamptz,
    ADD COLUMN password_changed_at timestamptz,
    ADD COLUMN auth_version bigint NOT NULL DEFAULT 0,
    ADD CONSTRAINT users_verified_email_consistency CHECK
        ((email IS NULL AND email_verified_at IS NULL)
          OR (email IS NOT NULL AND email = lower(btrim(email)) AND email_verified_at IS NOT NULL));

CREATE UNIQUE INDEX users_email_case_insensitive_unique
    ON users (lower(email)) WHERE email IS NOT NULL;

ALTER TABLE user_sessions ADD COLUMN auth_version bigint NOT NULL DEFAULT 0;

CREATE TABLE auth_enrollments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    user_id uuid NOT NULL REFERENCES users(id),
    account_version bigint NOT NULL,
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active_challenge_id uuid
);
CREATE INDEX auth_enrollments_expires_idx ON auth_enrollments (expires_at);

CREATE TABLE auth_challenges (
    id uuid PRIMARY KEY,
    scope_hash bytea NOT NULL CHECK (octet_length(scope_hash) = 32),
    purpose text NOT NULL CHECK (purpose IN ('registration', 'enrollment', 'recovery')),
    user_id uuid REFERENCES users(id),
    enrollment_id uuid REFERENCES auth_enrollments(id) ON DELETE CASCADE,
    account_version bigint,
    recipient text NOT NULL CHECK (recipient = lower(btrim(recipient))),
    registration_name text,
    registration_phone text,
    registration_hash text,
    otp_digest bytea NOT NULL CHECK (octet_length(otp_digest) = 32),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    resend_at timestamptz NOT NULL,
    failed_attempts integer NOT NULL DEFAULT 0 CHECK (failed_attempts >= 0),
    max_attempts integer NOT NULL CHECK (max_attempts BETWEEN 1 AND 5),
    consumed_at timestamptz,
    invalidated_at timestamptz,
    grant_hash bytea UNIQUE CHECK (grant_hash IS NULL OR octet_length(grant_hash) = 32),
    grant_expires_at timestamptz,
    grant_consumed_at timestamptz,
    CHECK (expires_at > created_at AND resend_at > created_at),
    CHECK ((purpose = 'registration' AND user_id IS NULL AND enrollment_id IS NULL AND account_version IS NULL
              AND registration_name IS NOT NULL AND registration_phone IS NOT NULL AND registration_hash IS NOT NULL)
       OR (purpose = 'enrollment' AND user_id IS NOT NULL AND enrollment_id IS NOT NULL AND account_version IS NOT NULL
              AND registration_name IS NULL AND registration_phone IS NULL AND registration_hash IS NULL)
       OR (purpose = 'recovery' AND user_id IS NOT NULL AND enrollment_id IS NULL AND account_version IS NOT NULL
              AND registration_name IS NULL AND registration_phone IS NULL AND registration_hash IS NULL))
);
CREATE INDEX auth_challenges_expires_idx ON auth_challenges (expires_at);
CREATE INDEX auth_challenges_enrollment_idx ON auth_challenges (enrollment_id) WHERE enrollment_id IS NOT NULL;

CREATE TABLE auth_rate_limits (
    bucket bytea PRIMARY KEY CHECK (octet_length(bucket) = 32),
    hits integer NOT NULL CHECK (hits > 0),
    window_until timestamptz NOT NULL
);
CREATE INDEX auth_rate_limits_expiry_idx ON auth_rate_limits (window_until);

CREATE TABLE auth_email_policy (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    enforced_at timestamptz
);
INSERT INTO auth_email_policy (singleton) VALUES (true);

COMMIT;
