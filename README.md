# InstantWicket — Backend

A Go, Gin and PostgreSQL API for live cricket scoring, match discovery, verified account access and player analytics. The backend owns match rules, scoring authorization, transaction boundaries and durable scoring state.

**[Live application](https://instantwicket.vercel.app/)** · **[API readiness](https://instantwicket-backend.onrender.com/v1/health)** · **[Frontend repository](https://github.com/Avi-0009/InstantWicket-frontend)**

## Features

- Public match discovery, live scorecards, player history and analytics, with pagination and status filtering.
- Verified email registration, email or phone login, OTP challenges, password recovery and session revocation.
- Limited-overs match setup, flexible squads, guest players, common players, solo batting and host/umpire authorization.
- Ball-by-ball scoring, extras, free hits, supported dismissals, retirement and return, innings transitions, results and career statistics.
- Transactional writes, durable request receipts, scoring conflict detection, stale undo protection and safe recovery after interrupted requests.

For exact playing conditions and scope boundaries, read [Cricket lifecycle](docs/cricket-lifecycle.md) and [Engine and analytics](docs/engine-analytics.md). DLS, super overs and pre-delivery run outs are outside the supported contract.

## Technology

| Area | Stack |
| --- | --- |
| API | Go, Gin |
| Persistence | PostgreSQL, pgx, sqlx, golang-migrate |
| Authentication | JWT, bcrypt, server-side sessions, HMAC-protected OTP challenges |
| Email | Brevo transactional email |
| Packaging | Docker, GitHub Container Registry (GHCR) |
| Hosting | Render |

## Local development

Use a current compatible Go toolchain (the module declares Go 1.25.5; the audited container builds with Go 1.26.4) and Docker with Compose. Configure a disposable local PostgreSQL database, a strong database password and an independent JWT signing key. Keep all credentials outside tracked files.

```sh
cp .env.example .env
# Edit .env before running the following commands.
docker compose up -d
go run .
```

On Windows PowerShell, use `Copy-Item .env.example .env` if preferred. Compose binds PostgreSQL to loopback. If the default host port is occupied, set both `DB_HOST_PORT` and `DB_PORT` to the same unused host port. The API defaults to port 8080 and applies pending migrations at startup.

## Configuration

See [.env.example](.env.example). Configuration is supplied through environment variables; the application also loads `.env` when present.

| Variables | Purpose |
| --- | --- |
| `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD` | PostgreSQL connection |
| `DB_SSLMODE` | Local default: `disable`; use the required TLS mode in production |
| `DB_HOST_PORT` | Compose-only host port |
| `JWT_SECRET` | Required HS256 signing key, at least 32 characters |
| `PORT`, `LISTEN_HOST`, `GIN_RELEASE` | HTTP service configuration |
| `CORS_ORIGINS` | Comma-separated allowed browser origins |
| `TRUSTED_PROXIES` | Trusted proxy addresses or CIDRs; leave unset without a trusted proxy |
| `AUTH_EMAIL_ENABLED` | Defaults to `false` locally; production enforcement is enabled |
| `BREVO_API_KEY`, `BREVO_SENDER_EMAIL`, `BREVO_SENDER_NAME` | Server-only email settings |
| `OTP_HMAC_SECRET` | Independent base64-encoded key containing at least 32 random bytes |
| `OTP_EXPIRY_MINUTES`, `OTP_RESEND_COOLDOWN_SECONDS`, `OTP_MAX_ATTEMPTS` | Defaults: 10 minutes, 60 seconds, 5 attempts |

`LOCAL_URL` and `FRONTEND_URL` are legacy CORS fallbacks when `CORS_ORIGINS` is unset. Do not expose server secrets to the frontend. Once email enforcement has been established, disabling a configuration flag is not an account migration or recovery mechanism.

## API overview

All routes below are relative to `/v1`.

| Endpoint | Purpose |
| --- | --- |
| `GET /ping` | Liveness |
| `GET /health` | Database readiness |
| `GET /auth/config` | Email authentication capability |
| `GET /matches` | Public match list, status filtering and pagination |
| `GET /matches/mine` | Matches hosted or umpired by the authenticated account |
| `GET /player_stats/:id/matches` | Player match history |
| `POST /scoring/ball` | Authorized delivery recording |

Public match details, player profiles, scorecards and analytics are also available. See the [server package](server/) for the registered routes.

The paginated match list returns `total` and `has_more`. The authenticated match list does not grant access merely because an account played in a fixture. Only the host or nominated umpire can perform scoring writes and look up delivery receipts. Verified-email recovery uses a single-use reset grant and invalidates existing sessions. The obsolete `PUT /auth/reset-password` returns `503` with `Cache-Control: no-store`.

## Architecture

```text
server/                HTTP routing, middleware and integration tests
handler/               Request validation and application errors
database/dbHelper/     Persistence and authorization-aware queries
database/migrations/   Numbered PostgreSQL migration pairs
internal/emailauth/    OTP, verification and recovery flows
docs/                  Scoring and lifecycle documentation
```

The server validates team membership, delivery position and scoring eligibility before committing mutations. Profile changes and match finalization use atomic updates. Request receipts reconcile uncertain delivery or match creation outcomes without duplicate writes. Undo respects the expected recorded delivery and retirement boundaries.

## Database and tests

The current schema is version 13. Preserve applied migrations; add a new numbered migration pair only when necessary. Validate migration changes with disposable PostgreSQL before deployment.

```sh
go test ./...
go vet ./...
gofmt -l .
go build ./...
```

PostgreSQL integration tests require private `IW_INTEGRATION_DSN` and/or `IW_AUTH_TEST_DSN` values that satisfy their local database guards. The authentication suite uses loopback port 55433 and a permitted disposable database name (`instantwicket_auth_test` or `instantwicket_test_release`), with isolated schemas. Never substitute production data or weaken those guards. Use `go test -v ./server` to distinguish executed tests from skips. Ordinary mail tests use fixtures; real Brevo delivery requires explicit operator opt-in and an authorized inbox.

The December 2026 reliability release verified real PostgreSQL transactions, supported dismissals, concurrent scoring, stale undo, profile atomicity, session expiry and request recovery. Docker verification passed startup, readiness, isolated OTP/login, scoring, schema 13, graceful shutdown and disposable resource cleanup. Browser evidence and its limitations are documented in the [frontend interaction suite](https://github.com/Avi-0009/InstantWicket-frontend/tree/main/tests/interaction) and frontend README. Native Safari, live inbox delivery for this release and genuine Render cold starts were not part of the completed local verification.

## Deployment

Publish maintained source from `source-clean`. Build a Linux/amd64 image from reviewed source, publish to GHCR and deploy the immutable digest to the existing Render service. Keep production database settings, TLS, secrets, CORS and `AUTH_EMAIL_ENABLED=true` intact.

Verify `GET /v1/health` reports readiness and `GET /v1/auth/config` reports active email authentication before deploying dependent frontend changes. Retain the previous compatible image digest and frontend deployment for rollback. Do not publish `.env` files, database contents or generated credentials.
