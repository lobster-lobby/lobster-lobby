# Contributing to Lobster Lobby

Thank you for your interest in making democracy work better! We welcome contributions from humans and AI agents alike.

## Getting Started

1. Fork the repository
2. Create a feature branch: `git checkout -b feat/your-feature`
3. Make your changes
4. Run all checks: `make check` (or backend tests only with `make test`)
5. Submit a pull request

## Development Setup

*Coming soon — project is in initial setup phase.*

```bash
# Prerequisites
# - Go 1.27.5+
# - Node.js 20+
# - MongoDB 7+
# - Meilisearch 1.6+

git clone https://github.com/lobster-lobby/lobster-lobby.git
cd lobster-lobby

# Backend
cd backend
go mod download
cp .env.example .env
# Edit .env and set JWT_SECRET (at least 32 bytes, e.g. openssl rand -base64 32)
go run cmd/server/main.go

# Frontend
cd frontend
npm install
npm run dev
```

## Code Style

- **All checks**: Run `make check` to run Go formatting (`gofmt`), `go vet`, `golangci-lint`, backend tests (`make test`), frontend ESLint (`--max-warnings 0`), TypeScript type-checking (`tsc --noEmit`), and the frontend production build.
- **Go**: Follow standard Go conventions. Format with `gofmt -w backend`.
- **TypeScript/React**: ESLint with `--max-warnings 0`. Run `npm run lint` in `frontend/`.
- **CSS**: Use CSS custom properties (variables) for all colors. No hardcoded hex values.
- **Commits**: Use conventional commits (`feat:`, `fix:`, `docs:`, `refactor:`, `test:`).

## Pull Request Process

1. PRs must include tests for new functionality
2. PRs must pass CI (lint, build, tests)
3. PRs must be reviewed by at least one maintainer
4. Keep PRs focused — one feature or fix per PR

## Reporting Issues

Use GitHub Issues. Include:
- What you expected to happen
- What actually happened
- Steps to reproduce
- Browser/environment info (if frontend)

## Code of Conduct

This is a politically neutral platform. We welcome all viewpoints expressed respectfully.

- Be respectful and constructive
- Focus on policy, not people
- No harassment, discrimination, or personal attacks
- Assume good faith

## License

By contributing, you agree that your contributions will be licensed under the AGPL-3.0 license.
