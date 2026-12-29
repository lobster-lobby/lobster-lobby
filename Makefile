GOFLAGS ?= -trimpath

.PHONY: check test fmt-check vet lint test-backend test-scripts test-frontend lint-frontend typecheck-frontend build-frontend check-backend check-frontend license-check

check: check-backend check-frontend license-check

test: test-backend

check-backend: fmt-check vet lint test-backend test-scripts

check-frontend: test-frontend lint-frontend typecheck-frontend build-frontend

fmt-check:
	@unformatted=$$(gofmt -l backend); \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted Go files:"; \
		echo "$$unformatted"; \
		echo "Run 'gofmt -w backend' to fix."; \
		exit 1; \
	fi

vet:
	cd backend && GOFLAGS="$(GOFLAGS)" go vet ./...

lint:
	cd backend && golangci-lint run ./...

test-backend:
	cd backend && GOFLAGS="$(GOFLAGS)" go test -race -count=1 ./... -timeout 120s

test-scripts:
	./scripts/deploy_test.sh

test-frontend:
	cd frontend && npm test

lint-frontend:
	cd frontend && npm run lint

typecheck-frontend:
	cd frontend && npx tsc --noEmit

build-frontend:
	cd frontend && npm run build

license-check:
	node scripts/check-licenses.mjs
