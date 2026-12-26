SHELL := /bin/bash
-include .env
export

GOOSE_VERSION    := v3.24.1
SQLC_VERSION     := v1.31.1
GOLANGCI_VERSION := v2.15.0
OAPI_TS          := openapi-typescript@7.13.0
SPECTRAL         := @stoplight/spectral-cli@6.17.1

.DEFAULT_GOAL := help
ENV_FILE ?= .env.prod
PROD := ENV_FILE=$(ENV_FILE) ./scripts/prod-run.sh
TAG ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo local)
REL := dist/releases/$(TAG)
PM2_NAME ?= $(notdir $(CURDIR))
export PM2_NAME WITH_WEB

.PHONY: doc-text doc-shots test-shots test-e2e figcraft-setup prod-build prod-migrate prod-up prod-down prod-logs prod-ps help init setup dev dev-api dev-web db-up db-down migrate-up migrate-down migrate-new gen db-ddl db-ddl-check \
        lint lint-api lint-web test test-api test-web docs-lint docs-serve mockups-index skills-update trace-check backlog hive hive-monitor hive-test prod-launch hive-install hive-uninstall hive-start hive-stop hive-restart hive-status hive-logs verify browser-setup browser-check browser-test site-publish

help: ## List targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  %-16s %s\n",$$1,$$2}'

init: ## Rename project: make init NAME=myapp
	@test -n "$(NAME)" || (echo "usage: make init NAME=myapp"; exit 1)
	grep -rl --exclude-dir={node_modules,.git,.svelte-kit} -e 'example.com/app' -e '<PROJECT>' . | xargs sed -i 's#example.com/app#example.com/$(NAME)#g; s#<PROJECT>#$(NAME)#g'

figcraft-setup: ## Register headless FigCraft for this project (STRICT=1 fails when figcraft-cli is missing)
	./scripts/figcraft-setup.sh
setup: ## Install deps, tools, git hooks
	cd backend && go mod download
	cd frontend && npm ci
	@# Tools are compiled only when missing or at another version: the compile is heavy and shared across projects.
	@goose -version 2>/dev/null | grep -q '$(GOOSE_VERSION)' || go install github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION)
	@sqlc version 2>/dev/null | grep -q '$(SQLC_VERSION)' || go install github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
	@golangci-lint --version 2>/dev/null | grep -q '$(GOLANGCI_VERSION)' || go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)
	@test -f .env || cp .env.example .env
	git config core.hooksPath .githooks
	@./scripts/figcraft-setup.sh

dev: ## API on PORT + web on WEB_PORT (defaults 8080 and 5173)
	$(MAKE) -j2 dev-api dev-web
dev-api:
	cd backend && go run ./cmd/api
dev-web:
	cd frontend && npm run dev -- --port $${WEB_PORT:-5173} --strictPort

db-up: ## Start postgres (shared Sabit Hive instance when SHARED_DB=1, else docker compose db)
	./scripts/db.sh up
db-down:
	./scripts/db.sh down
migrate-up: ## Apply migrations
	goose -dir backend/db/migrations postgres "$$DATABASE_URL" up
migrate-down: ## Roll back one migration
	goose -dir backend/db/migrations postgres "$$DATABASE_URL" down
migrate-new: ## Create migration: make migrate-new NAME=add_orders
	goose -dir backend/db/migrations create $(NAME) sql

gen: ## sqlc + TS API types from openapi.yaml
	cd backend && if ls db/queries/*.sql >/dev/null 2>&1; then sqlc generate; fi
	cd frontend && npx --yes $(OAPI_TS) ../docs/api/openapi.yaml -o src/lib/api/schema.d.ts

db-ddl: ## Dump schema to docs/database/schema.sql
	./scripts/db.sh dump > docs/database/schema.sql
db-ddl-check: ## Fail if schema.sql differs from the migrated database
	./scripts/db.sh dump | diff -u docs/database/schema.sql -

lint: lint-api lint-web ## Lint both sides
lint-api:
	cd backend && gofmt -l . | (! grep .) && golangci-lint run ./...
lint-web:
	cd frontend && npm run lint && npm run check

test: test-api test-web ## Test both sides
test-api:
	cd backend && go test -race ./...
test-web:
	cd frontend && npm run test:unit -- --run
test-shots: ## Playwright screenshot specs (SHOTS=1), writes docs/design/screenshots
	cd frontend && SHOTS=1 npm run test:e2e -- screenshots
doc-text: ## Text of a page on a running local build: make doc-text URL=http://localhost:PORT/path [FORMAT=text|markdown]
	./scripts/doc-text.sh
doc-shots: ## Screenshots for user docs: make doc-shots ITEM=BL-### (WIDTHS="1280 360", SKIP_RUN=1), writes docs/user/assets
	./scripts/doc-shots.sh
test-e2e: ## Playwright end-to-end tests (E2E=name filters; PW_CHROMIUM_PATH in .env for hosts Playwright does not support)
	cd frontend && npm run test:e2e -- $(E2E)

docs-lint: ## Lint OpenAPI with Spectral
	npx --yes $(SPECTRAL) lint docs/api/openapi.yaml --ruleset docs/api/.spectral.yaml --fail-severity=warn
docs-serve: ## Stoplight Elements at http://localhost:8081
	@echo "http://localhost:8081"; python3 -m http.server 8081 --directory docs/api

mockups-index: ## Rebuild docs/design/mockups/INDEX.md
	./scripts/mockups-index.sh

skills-update: ## Refresh vendored antislop skills
	./scripts/skills-update.sh

backlog: ## List backlog items (stage, owner, status)
	./scripts/backlog-list.sh

hive: ## Run Sabit Hive: the agent team and its monitor (http://127.0.0.1:7777). Needs agy or kiro-cli logged in
	cd tools/swarm && go run . --root ../..
hive-monitor: ## Monitor only, starts no agents
	cd tools/swarm && go run . --root ../.. --no-run
hive-install: ## Run Sabit Hive as a background service (systemd user unit on Linux, launchd agent on macOS)
	./scripts/hive-service.sh install
hive-uninstall: ## Remove the background service
	./scripts/hive-service.sh uninstall
hive-start: ## Start the installed service
	./scripts/hive-service.sh start
hive-stop: ## Stop the installed service
	./scripts/hive-service.sh stop
hive-restart: ## Rebuild and restart the installed service (after git pull or editing its settings)
	./scripts/hive-service.sh restart
hive-status: ## Show the service state
	./scripts/hive-service.sh status
hive-logs: ## Follow the service log
	./scripts/hive-service.sh logs
hive-test: ## Test the scheduler and monitor (no credits used)
	cd tools/swarm && go vet ./... && go test -race -count=1 ./...
	@if command -v node >/dev/null; then node --test tools/swarm/webtest/*.test.mjs; else echo "node not found: skipped the monitor's model tests"; fi

browser-setup: ## Install the headless browser MCP's dependencies (uses an installed Chromium, downloads none)
	PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 npm ci --prefix tools/browser-mcp --no-audit --no-fund
browser-check: ## Start the headless browser, load a page, take a screenshot
	node tools/browser-mcp/server.mjs --check
browser-test: ## Test the headless browser MCP (needs a Chromium)
	cd tools/browser-mcp && node --test test/*.test.mjs

site-publish: ## Build the documentation site and publish it to the gh-pages branch
	./scripts/site-publish.sh

trace-check: ## Fail on broken REQ / mockup / operationId / test links
	./scripts/trace-check.sh

verify: ## The DoD gate (STRICT=1 or CI set: a skipped db-ddl-check fails)
	@before=$$(./scripts/gen-hash.sh); $(MAKE) --no-print-directory gen; after=$$(./scripts/gen-hash.sh); \
	  [ "$$before" = "$$after" ] || { echo "generated code was stale and is now regenerated: review it and rerun"; exit 1; }
	$(MAKE) lint test docs-lint trace-check
	@if ./scripts/db.sh running; then $(MAKE) db-ddl-check; \
	  elif [ -n "$(STRICT)$(CI)" ]; then echo "FAIL db-ddl-check cannot run: db is not running (STRICT/CI is set). Run: make db-up migrate-up"; exit 1; \
	  else echo "SKIPPED db-ddl-check (db not running: make db-up migrate-up). Set STRICT=1 to make this a failure."; fi

prod-build: ## Build a release into dist/releases/$(TAG) (WITH_WEB=1 adds the SvelteKit server)
	mkdir -p $(REL)
	cd backend && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ../$(REL)/api ./cmd/api
	cp -r backend/db/migrations $(REL)/migrations
	$(if $(WITH_WEB),cd frontend && npm ci && npm run build && cd .. && mkdir -p $(REL)/web && cp -r frontend/build frontend/package.json frontend/package-lock.json $(REL)/web/ && cd $(REL)/web && npm ci --omit=dev)
prod-migrate: ## Apply the release's migrations with goose (run before prod-up)
	@test -d $(REL)/migrations || { echo "no release $(TAG): run make prod-build first"; exit 1; }
	$(PROD) sh -c 'goose -dir $(REL)/migrations postgres "$$DATABASE_URL" up'
prod-up: ## Point dist/current at TAG and start or reload pm2 (rollback: make prod-up TAG=<old>)
	@test -x $(REL)/api || { echo "no release $(TAG): run make prod-build first"; exit 1; }
	ln -sfn releases/$(TAG) dist/current
	$(PROD) pm2 startOrReload ecosystem.config.cjs --update-env
	$(PROD) pm2 save
prod-launch: ## Public hostname for the release: Cloudflare DNS, nginx, certbot TLS, HTTPS check (STEP=dns|nginx|cert|check|render)
	ENV_FILE=$(ENV_FILE) ./scripts/prod-launch.sh $(or $(STEP),all)
prod-down: ## Stop and remove this app's pm2 processes (releases and data kept)
	-$(PROD) sh -c 'pm2 delete "$$PM2_NAME-api" "$$PM2_NAME-web"'
prod-logs: ## Follow pm2 logs for this app
	$(PROD) sh -c 'pm2 logs "$$PM2_NAME"'
prod-ps: ## Show pm2 status
	$(PROD) pm2 list

# Optional targets a preset adds (software-engineering-fde ships fde.mk). Absent file: nothing happens.
-include fde.mk
