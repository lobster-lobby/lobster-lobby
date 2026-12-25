# Repository Guide for Contributors and Coding Agents

This document describes where code and documentation live in Lobster Lobby, how to run checks locally, and which specifications govern behavior.

## Repository Layout

- `backend/` — Go (Gin) REST API server
  - `cmd/server/` — HTTP server entrypoint (`main.go`) and route registration (`routes.go`)
  - `cmd/seed/` — Sample database seeding tool
  - `config/` — Environment variable loader and validation (`config.go`)
  - `docs/` — Canonical OpenAPI specification (`openapi.yaml`) and `go:embed` wrapper (`embed.go`)
  - `handlers/` — HTTP handlers organized by domain, shared role checks (`roles.go`), and Swagger UI
  - `middleware/` — Request-ID, structured logging, standardized API errors, auth, admin guard, CORS, security headers, rate limiting, and panic recovery
  - `migrations/` — Versioned MongoDB schema/index migrations tracked in `schema_migrations`
  - `models/` — MongoDB document and API response types
  - `repository/` — MongoDB persistence layer
  - `services/` — Business logic (JWT, API keys, reputation, search, representatives)
- `frontend/` — React + TypeScript + Vite single-page application
  - `src/pages/` — Route-level pages
  - `src/components/` — Reusable UI and domain components
  - `src/contexts/` — Auth and theme React contexts
  - `src/formatting/` — Shared date and relative-time formatters
  - `src/hooks/` — Custom React hooks
  - `src/styles/` — Global styles, typography, and CSS custom properties
  - `src/types/` — Shared TypeScript interfaces
- `docs/` — Architecture, roadmap, and product requirements
- `scripts/` — Operational and CI helper scripts (deploy, license allow-list verification)
- `docker-compose.yml` — Local MongoDB 7 and Meilisearch services for development

## Governing Documentation

| Document | Governs |
|---|---|
| `docs/product-requirements/*.md` | Product requirements, feature scope, and module behavior |
| `docs/ARCHITECTURE.md` | System architecture, data model, security model, and data retention policy |
| `backend/docs/openapi.yaml` | Public REST API contract, request/response schemas, and standard error shape |
| `CONTRIBUTING.md` | Branching, commit conventions, code style, and PR expectations |
| `README.md` | Local setup, environment variables, and project overview |

When changing API contracts, behavior, or data retention rules, update the corresponding document in the same pull request.

## Running Checks and Tests

Run the full verification suite from the repository root:

```bash
make check          # Backend fmt, vet, lint, tests + frontend lint, typecheck, build + license check
make test           # Backend unit and integration tests
make license-check  # Verify backend and frontend dependency licenses against the permissive allow-list
```

Individual targets:

- `make fmt-check` — Verify `gofmt` formatting under `backend/`
- `make vet` — Run `go vet ./...`
- `make lint` — Run `golangci-lint run ./...` (enforces correctness and file/function size limits)
- `make test-backend` — Run `go test -race -count=1 ./...`
- `make lint-frontend` — Run `npm run lint` (`eslint . --max-warnings 0`)
- `make typecheck-frontend` — Run `npx tsc --noEmit`
- `make build-frontend` — Run `npm run build` (also emits `frontend/dist/THIRD-PARTY-LICENSES.txt`)

## Key Conventions

- **Standardized API Errors & Request IDs:** All HTTP error responses use `{ "error": "<message>", "code": "<STABLE_CODE>", "request_id": "<id>" }` via `middleware.WriteError` / `middleware.AbortWithError`. Every request carries an `X-Request-ID` header (preserved from the caller or generated automatically) that is included in access logs and error payloads.
- **Size Limits:** Function and file length limits are enforced through `backend/.golangci.yml` (`funlen`, `revive` `file-length-limit`) and `frontend/eslint.config.js` (`max-lines`, `max-lines-per-function`). Never delete or shorten comments to work around size limits; refactor into focused units instead.
- **Migrations:** Schema and index changes live in `backend/migrations/` as versioned, idempotent steps applied on startup and recorded in `schema_migrations`. Only expired `refresh_tokens` are removed automatically (via the TTL index on `expiresAt`); no other collection has automatic TTL document expiry.
- **Licenses:** Third-party dependencies must use permissive OSI-approved licenses verified by `scripts/check-licenses.mjs`. Production frontend builds emit `dist/THIRD-PARTY-LICENSES.txt`.
- **Secrets:** Never commit secrets, tokens, or private keys. CI runs `gitleaks` on every pull request.
