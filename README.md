# InstantWicket Backend

InstantWicket is a Go, Gin and PostgreSQL API for live cricket scoring, match discovery and player statistics. This source tree is based on the deployed backend revision `3a1a8f9611ee2460ff92f326e1ae7b2b2ab2c48e`.

## Local development

Install Go 1.25.5 or later and Docker with Compose. Create a local configuration and fill in a disposable database password and a separate random JWT signing key. Keep both values in your local environment or the ignored `.env` file. Generate the JWT key with a password manager or `openssl rand -base64 48`.

```sh
cp .env.example .env
# Edit .env before running either command below.
docker compose up -d
go run .
```

Compose binds PostgreSQL to loopback. Set both `DB_HOST_PORT` and `DB_PORT` to the same unused host port if the default is occupied. The API listens on port 8080 by default and applies pending migrations at startup. Use a disposable database for local work. Check liveness at `GET /v1/ping` and database readiness at `GET /v1/health`.

## Configuration

Configuration is supplied through the environment. The server also loads `.env` when present. See [the example](.env.example) for a starting point.

| Variables | Purpose |
| --- | --- |
| `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD` | Required database connection settings |
| `DB_SSLMODE` | Defaults to `disable` for local PostgreSQL. Use the TLS mode required by the production database. |
| `DB_HOST_PORT` | Compose-only host port |
| `JWT_SECRET` | Required HS256 signing key of at least 32 characters |
| `PORT`, `LISTEN_HOST`, `GIN_RELEASE` | HTTP port, bind address and Gin release mode |
| `CORS_ORIGINS` | Comma-separated list of allowed browser origins. Set the exact frontend origin in production. |
| `TRUSTED_PROXIES` | Comma-separated trusted proxy addresses or CIDRs. Leave unset without a trusted proxy. |
| `AUTH_EMAIL_ENABLED` | Defaults to `false`. Enable only after approval of the coordinated email rollout and legacy ownership policy. |
| `BREVO_API_KEY`, `BREVO_SENDER_EMAIL`, `BREVO_SENDER_NAME` | Server-only transactional mail settings for verified email authentication |
| `OTP_HMAC_SECRET` | Independent base64-encoded key containing at least 32 random bytes |
| `OTP_EXPIRY_MINUTES`, `OTP_RESEND_COOLDOWN_SECONDS`, `OTP_MAX_ATTEMPTS` | Defaults to 10 minutes, 60 seconds and 5 attempts |

Older local environments can use `LOCAL_URL` and `FRONTEND_URL` as the CORS fallback when `CORS_ORIGINS` is unset.

## API and authorization

- Public match discovery uses `GET /v1/matches`, with optional `status` (`ongoing`, `completed` or `abandoned`), `page` and `limit`. Paged results include `total` and `has_more`. Public match details, player history, scorecards and analytics remain available.
- `GET /v1/matches/mine` uses the authenticated account and returns only matches it created or was assigned to umpire. It uses the same filters and paging. Playing in a match does not grant access through this endpoint.
- Scoring writes and delivery receipt lookup require the match creator or assigned umpire. See [delivery history, idempotency and analytics](docs/engine-analytics.md).
- `GET /v1/auth/config` exposes the email authentication capability. The verified-email flow supports registration and verification, phone or email login, recovery challenges and a single-use password reset grant. Reset invalidates existing sessions. Legacy account ownership requires a separately approved review process.
- The obsolete `PUT /v1/auth/reset-password` returns `503` with `Cache-Control: no-store`.

The [server package](server/) defines route paths. [Handlers](handler/) validate inputs and map application errors. [Database helpers](database/dbHelper/) implement persistence and authorization-aware queries, and [email authentication](internal/emailauth/) owns OTP and recovery flows.

## Deployment and migrations

The Dockerfile builds the API from source. Render uses an immutable image digest, with environment secrets configured in the service. Keep production database access and secrets out of local builds. Deploy compatible API changes before dependent frontend changes. Use the health endpoint to verify readiness.

Schema version 13 is included. See [cricket lifecycle and local playing conditions](docs/cricket-lifecycle.md). Migration pairs live in [database/migrations](database/migrations/). Add a new numbered pair for a schema change and preserve applied migrations. Validate upgrades against a disposable database before release.

## Tests

```sh
go test ./...
go vet ./...
gofmt -l .
```

The PostgreSQL suites require loopback disposable databases and isolated schemas. Set `IW_INTEGRATION_DSN` and `IW_AUTH_TEST_DSN` privately in your test shell using the database names and ports accepted by their guards. Use `go test -v ./server` to distinguish executed suites from skips. Ordinary authentication tests use fixture accounts and an in-memory mail adapter. The separate real-mail smoke test requires an explicitly authorized inbox and operator opt-in.
