# Riwaq development commands. `make help` lists them.
.DEFAULT_GOAL := help
GO_MODULES := packages/go-common apps/admin/backend apps/portal/backend apps/drive/backend apps/meet/backend services/agent

help: ## List the commands
	@grep -E '^[a-z0-9-]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/:.*## /\t/' | sort

dev: ## Start PostgreSQL, Valkey, Keycloak, RustFS, Prometheus and the Admin, Portal and Drive backends (Ctrl+C stops the backends only)
	bash scripts/dev.sh

dev-web: ## Start the frontends: localhost:5181/admin/, :5182/, :5183/drive/ and :5184/meet/
	npm run dev -w @riwaq/admin-frontend & npm run dev -w @riwaq/portal-frontend & npm run dev -w @riwaq/drive-frontend & npm run dev -w @riwaq/meet-frontend & wait

dev-stop: ## Stop the development services. Data is kept
	bash scripts/dev.sh stop

generate: ## Regenerate database code, the icon sprite and the Keycloak theme
	cd apps/admin/backend && sqlc generate
	cd apps/drive/backend && sqlc generate
	cd apps/meet/backend && sqlc generate
	npm run icons
	npm run keycloak-theme

typecheck: ## Type-check every TypeScript package
	npm run typecheck

lint: ## Lint the frontends (ESLint) and every Go module (staticcheck)
	npm run lint
	@for m in $(GO_MODULES); do (cd $$m && go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...) || exit 1; done

test-web: ## Unit tests of the TypeScript packages
	npm test

test-go: ## Go tests of every module. Needs Docker: they start real PostgreSQL, Valkey, Keycloak and directory servers
	@for m in $(GO_MODULES); do (cd $$m && go vet ./... && go test ./... -count=1 -p 1 -timeout 40m) || exit 1; done

test-e2e: ## Browser tests against the running development environment
	npx playwright test

test-routing: ## Both address layouts as deployed: Admin image, Keycloak, Caddy with TLS, then Chrome. Needs Docker
	bash scripts/routing-test.sh

test-agent: ## The Agent image against real Docker, with a decoy project it must not touch. Needs Docker
	bash scripts/agent-test.sh

test-install: ## A fresh server in a disposable container: installer, wizard in Chrome, sign-in, a change of address. Needs Docker
	bash scripts/install-test.sh

test-upkeep: ## Updates (by digest, offline, one that fails and is undone), backup and restore on a disposable server. Needs Docker
	bash scripts/upkeep-test.sh

test: lint typecheck test-web test-go ## Everything except the browser tests

fmt: ## Format Go code
	@for m in $(GO_MODULES); do (cd $$m && gofmt -w .) || exit 1; done

.PHONY: help dev dev-web dev-stop generate typecheck lint test-web test-go test-e2e test-routing test-agent test-install test-upkeep test fmt
