COMPOSE ?= podman compose
DEV     := $(COMPOSE) -f compose.dev.yaml

# Address the app of the development system listens on. The passwords of its accounts are published, so by default only this computer
# reaches it. To try it on a phone in a network you trust: make dev DEV_ADDRESS=0.0.0.0 (make run takes it as well). Without a value,
# or with an empty one, both take 127.0.0.1: make run here, make dev in compose.dev.yaml.

DEV_DB_URL := postgres://respawn:respawn@localhost:5432/respawn?sslmode=disable

.PHONY: run db db-stop dev dev-down dev-logs dev-reset psql tidy fmt vet test lint licenses pins vulncheck e2e image

## Local: only Postgres in a container, app directly with Go
run:            ## Start the app locally (first: make db); creates test accounts on the first start
	APP_ENV=development APP_ADDR=$(or $(DEV_ADDRESS),127.0.0.1):8080 APP_SAMPLE_DATA=true APP_SECRET_KEY=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef DATABASE_URL="$(DEV_DB_URL)" MEDIA_DIR=./data/media go run ./cmd/server

db:             ## Start only the dev database
	$(DEV) up -d db

keycloak:       ## Start Keycloak (realm "respawn") next to make db + make run; set APP_SAMPLE_KEYCLOAK_ISSUER_URL/_INTERNAL_URL yourself, make run stays local
	$(DEV) up -d keycloak

db-stop:
	$(DEV) stop db

## Development entirely in a container (hot reload)
dev:            ## Start the dev environment
	$(DEV) up --build

dev-down:       ## Stop the dev environment
	$(DEV) down

dev-logs:
	$(DEV) logs -f app

dev-reset:      ## Delete the dev environment including the database
	$(DEV) down -v

psql:           ## psql shell in the dev database
	$(DEV) exec db psql -U respawn -d respawn

## Go
tidy:
	go mod tidy

fmt:
	gofmt -w .

vet:
	go vet ./...

test:
	go test ./...

# Static analysis with pinned tools (via go run, they do not end up in go.mod).
# -tags e2e, so that helpers of the integration tests count as used. Unused
# CSS classes are shown by scripts/unused-css.sh, broken relative links in README and docs/
# by scripts/check-docs-links.sh. Templates call methods/fields by name
# – neither tool sees that, so search web/templates before deleting anything.
# scripts/check-architecture checks the layers handler → service → store and the length of
# files and functions; its exceptions.txt lists the known violations and only gets shorter.
# scripts/check-licenses fails after every change of a dependency until make licenses has run.
# scripts/check-pins wants a digest for every base image and a commit for every action.
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2
DEADCODE    := golang.org/x/tools/cmd/deadcode@v0.52.0

lint:           ## staticcheck + deadcode + unused CSS classes + links and names in the wiki + German outside web/templates + layers and lengths + license texts + checksums of images and actions
	go run $(STATICCHECK) -tags e2e ./...
	go run $(DEADCODE) -test -tags e2e ./...
	sh scripts/unused-css.sh
	bash scripts/check-docs-links.sh
	go run ./scripts/check-docs-names
	go run ./scripts/check-language
	go run ./scripts/check-architecture
	go run ./scripts/check-licenses
	go run ./scripts/check-pins

licenses:       ## Write THIRD_PARTY_LICENSES.txt again (after every new, updated or removed dependency)
	go run ./scripts/check-licenses -write

pins:           ## Write the current digests of the base images into the Dockerfile, before every release (needs internet)
	go run ./scripts/check-pins -write

# Known vulnerabilities: govulncheck (pinned like the tools above) compares the
# dependencies and the standard library with the Go vulnerability database and
# reports only vulnerabilities whose vulnerable functions our code reaches. It
# downloads the database, so it needs internet access – therefore not part of lint.
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.9.0

vulncheck:      ## govulncheck: known vulnerabilities in dependencies and the standard library (needs internet)
	go run $(GOVULNCHECK) ./...

# Integration tests (test/e2e): own throwaway Postgres on port 25433, wait at most
# 30 s for readiness, run the tests and always stop the container afterwards
# (--rm removes it) – also on failure. The port stays below 32768: Linux hands out
# the ones above for outgoing connections, and then the container cannot start.
# Two suites at the same time (e.g. in two worktrees) need their own container and port:
# make e2e E2E_CONTAINER=respawn-e2e-b E2E_PORT=25434
E2E_CONTAINER := respawn-e2e-go
E2E_PORT      := 25433
E2E_DB_URL     = postgres://respawn:respawn@127.0.0.1:$(E2E_PORT)/respawn?sslmode=disable

e2e:            ## Integration tests against a throwaway database
	podman run -d --rm --name $(E2E_CONTAINER) -e POSTGRES_USER=respawn -e POSTGRES_PASSWORD=respawn \
	  -e POSTGRES_DB=respawn -p 127.0.0.1:$(E2E_PORT):5432 docker.io/library/postgres:18-alpine >/dev/null
	@trap 'podman stop $(E2E_CONTAINER) >/dev/null' EXIT; \
	  for i in $$(seq 1 30); do \
	    podman exec $(E2E_CONTAINER) pg_isready -h 127.0.0.1 -U respawn -d respawn >/dev/null 2>&1 && break; sleep 1; \
	  done; \
	  E2E_DATABASE_URL="$(E2E_DB_URL)" go test -tags e2e -count=1 -timeout 30m ./test/e2e/...

## Production image
# Builds locally the same image as Gitea Actions (.gitea/workflows/container-image.yaml),
# only with a fixed name and without push – e.g. to try out deploy/compose.example.yaml
# with RESPAWN_IMAGE=localhost/respawn and RESPAWN_VERSION=dev.
image:          ## Build the production image locally (localhost/respawn:dev, no push)
	CONTAINER_CLI=podman IMAGE_NAME=localhost/respawn IMAGE_TAG=dev \
	  GIT_REF=refs/heads/$$(git branch --show-current) GIT_SHA=$$(git rev-parse HEAD) \
	  bash scripts/container-image.sh
