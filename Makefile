.PHONY: help default build build-dev build-bin build-linux caddy setup setup-go setup-node setup-playwright bump-version sync-openapi-version validate-openapi backup-db test test-fast test-all test-go test-go-race test-go-cover test-unit test-cli test-api test-api-cli test-browser test-browser-full lint vulncheck ci-bootstrap ci-bootstrap-verify ci-bootstrap-browser ci-bootstrap-publish ci ci-verify ci-browser ci-publish clean release release-prepare release-build release-checksums release-formula homebrew release-sbom release-publish release-commit release-clean docker docker-push publish docker-up docker-down deploy

VERSION_FILE  := cmd/tk/VERSION
VERSION       := $(shell cat $(VERSION_FILE) 2>/dev/null | tr -d '[:space:]')
# Release tag in the shared tap repo is project-prefixed (ticket-vX.Y.Z) so it
# never collides with sibling projects that publish to the same repo.
RELEASE_TAG   := ticket-v$(VERSION)
GITHUB_REPO   := simonski/ticket
# Release binaries are hosted on the PUBLIC tap repo so `brew install` can
# download them anonymously even when the source repo ($(GITHUB_REPO)) is
# private. The formula urls in homebrew/ticket.rb.tmpl point at this repo.
DIST_REPO     := simonski/homebrew-tap
TAP_REPO      := simonski/homebrew-tap
GHCR_IMAGE    := ghcr.io/simonski/ticket
DIST_DIR      := dist
RELEASE_DARWIN_ARM64 := $(DIST_DIR)/tk_$(VERSION)_darwin_arm64.tar.gz
RELEASE_DARWIN_AMD64 := $(DIST_DIR)/tk_$(VERSION)_darwin_amd64.tar.gz
RELEASE_LINUX_AMD64  := $(DIST_DIR)/tk_$(VERSION)_linux_amd64.tar.gz
RELEASE_LINUX_ARM64  := $(DIST_DIR)/tk_$(VERSION)_linux_arm64.tar.gz
RELEASE_TARBALLS := $(RELEASE_DARWIN_ARM64) $(RELEASE_DARWIN_AMD64) $(RELEASE_LINUX_AMD64) $(RELEASE_LINUX_ARM64)

EXE_DEV_URL ?= ticket.exe.xyz

default: help

help:
	@printf "Available targets (run any; granular sub-targets exist in the Makefile):\n\n"
	@printf "Build & run:\n"
	@printf "  make setup            Install dev dependencies (Go + Node + Playwright).\n"
	@printf "  make build            Build ./bin/tk (does not change the version).\n"
	@printf "  make build-linux      Cross-build a linux/amd64 binary into ./bin/tk-linux.\n"
	@printf "  make caddy            Local HTTPS reverse proxy https://ticket.localhost.\n"
	@printf "  make dev              Print env vars for local development mode.\n"
	@printf "  make clean            Remove built binaries from ./bin.\n\n"
	@printf "Test & lint:\n"
	@printf "  make test             Fast default: unit tests.\n"
	@printf "  make test-fast        Go tests for the CLI and server.\n"
	@printf "  make test-api         CLI/API contract tests.\n"
	@printf "  make test-browser     Browser and CLI end-to-end test.\n"
	@printf "  make test-browser-full  Full browser end-to-end suite.\n"
	@printf "  make test-all         Run the Go and browser suites.\n"
	@printf "  make test-go-cover    Report Go test coverage.\n"
	@printf "  make lint             golangci-lint + gosec.\n"
	@printf "  make vulncheck        govulncheck on all Go packages.\n\n"
	@printf "CI (mirrors GitHub Actions):\n"
	@printf "  make ci               ci-verify + ci-browser.\n"
	@printf "  make ci-verify        Verify job: openapi + coverage + build + lint + vulncheck.\n"
	@printf "  make ci-browser       Browser job.\n"
	@printf "  make ci-bootstrap     Install deps for the CI parity flow.\n\n"
	@printf "Release & deploy:\n"
	@printf "  make publish          Bump version, build + push Docker images to GHCR.\n"
	@printf "  make release          Full release: binaries + checksums + SBOM + formula + tap.\n"
	@printf "  make docker           Build the local Docker image.\n"
	@printf "  make docker-up        Start deploy/compose.yaml (uses deploy/.env).\n"
	@printf "  make docker-down      Stop deploy/compose.yaml.\n"
	@printf "  make deploy           Copy the deploy bundle to the EXE_DEV_URL host.\n\n"
	@printf "Granular test-*, release-*, ci-bootstrap-*, and *-bin sub-targets exist for\n"
	@printf "composition and CI; see the Makefile for the full list.\n\n"
# build compiles the binary WITHOUT touching the version. The version (and the
# OpenAPI version) only advance when publishing/releasing (see publish /
# release), so day-to-day builds never churn cmd/tk/VERSION or internal/ticket/openapi.json.
build: build-bin

build-dev:
	@$(MAKE) build-bin

build-bin:
	@mkdir -p bin
	go build -o ./bin/tk ./cmd/tk

build-linux:
	@mkdir -p ./bin
	DOCKER_BUILDKIT=1 docker buildx build --platform linux/amd64 --target artifact --output type=local,dest=./bin .
	@chmod +x ./bin/tk-linux

caddy:
	caddy run --config ./deploy/Caddyfile


setup: setup-go setup-node setup-playwright

setup-go:
	go mod download
	go install golang.org/x/vuln/cmd/govulncheck@latest
	go install github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@latest
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
	go install github.com/securego/gosec/v2/cmd/gosec@latest

lint:
	golangci-lint run ./...
	gosec ./...

vulncheck:
	govulncheck ./...

setup-node:
	npm ci

setup-playwright:
	npx playwright install chromium

bump-version:
	@if [ ! -f "$(VERSION_FILE)" ]; then \
		printf "0.1.0\n" > "$(VERSION_FILE)"; \
	else \
		version=$$(tr -d '[:space:]' < "$(VERSION_FILE)"); \
		major=$${version%%.*}; \
		rest=$${version#*.}; \
		minor=$${rest%%.*}; \
		patch=$${rest##*.}; \
		patch=$$((patch + 1)); \
		printf "%s.%s.%s\n" "$$major" "$$minor" "$$patch" > "$(VERSION_FILE)"; \
	fi

sync-openapi-version:
	@perl -pi -e 's/("info":.*?"version":")[^"]+/$${1}$(VERSION)/' internal/ticket/openapi.json

release-prepare:
	@$(MAKE) bump-version
	@$(MAKE) sync-openapi-version

validate-openapi:
	@python3 -c 'import json; d=json.load(open("internal/ticket/openapi.json")); assert d["openapi"] and d["info"]["title"] and d["info"]["version"] and d["paths"]'

backup-db:
	./scripts/backup_ticket_db.sh

test: test-unit
test-fast: test-go
test-all: test-go test-browser-full

test-go:
	go test ./...

test-go-race:
	go test -race ./...

test-unit:
	go test ./internal/password ./internal/ticket

test-cli:
	go test ./cmd/tk

test-api-cli:
	go test ./cmd/tk ./internal/ticket

test-api: test-api-cli

ci-bootstrap: ci-bootstrap-verify ci-bootstrap-browser
ci-bootstrap-verify: setup-go setup-node
ci-bootstrap-browser: setup-node setup-playwright
ci-bootstrap-publish: setup-go
ci-verify: validate-openapi test-go-cover build-dev lint vulncheck
ci-browser: test-browser-full
ci: ci-verify ci-browser
ci-publish: docker-push release-publish

test-go-cover:
	go test -cover ./...

playwright-ready:
	@if [ ! -d node_modules ]; then $(MAKE) setup-node; fi
	npx playwright install chromium

test-browser-full: playwright-ready build-bin
	npx playwright test -c tests/playwright.config.js $(if $(PLAYWRIGHT_GREP),-g "$(PLAYWRIGHT_GREP)",)

test-browser: test-browser-full

# ─── release ──────────────────────────────────────────────────────────────────
# Produces cross-platform tarballs in ./dist, creates a GitHub release, and
# pushes the updated Homebrew formula to the simonski/homebrew-tap repo.
# Prerequisites: go, gh (GitHub CLI), shasum, cyclonedx-gomod, git.
#
# Usage:
#   make release          → full end-to-end release (alias for release-publish)
#   make release-publish  → build + checksums + SBOM + formula + GitHub release + tap update

RELEASE_PLATFORMS := darwin/arm64 darwin/amd64 linux/amd64 linux/arm64

release-clean:
	@rm -rf $(DIST_DIR)

release-build:
	@$(MAKE) release-clean
	@mkdir -p $(DIST_DIR)
	@echo "Building v$(VERSION) for all platforms..."
	@for platform in $(RELEASE_PLATFORMS); do \
		os=$$(echo $$platform | cut -d/ -f1); \
		arch=$$(echo $$platform | cut -d/ -f2); \
		name=tk_$(VERSION)_$${os}_$${arch}; \
		outdir=$(DIST_DIR)/$$name; \
		mkdir -p $$outdir; \
		printf "  %-32s" "$$os/$$arch"; \
		GOOS=$$os GOARCH=$$arch go build -o $$outdir/tk ./cmd/tk && echo "ok" || exit 1; \
		tar -czf $(DIST_DIR)/$${name}.tar.gz -C $$outdir tk; \
		rm -rf $$outdir; \
	done
	@echo "Tarballs written to $(DIST_DIR)/"

release-checksums: release-build
	@echo "Computing SHA256 checksums..."
	@cd $(DIST_DIR) && \
		for f in *.tar.gz; do \
			shasum -a 256 "$$f"; \
		done | tee checksums.txt
	@echo "Checksums written to $(DIST_DIR)/checksums.txt"

release-sbom:
	@echo "Generating CycloneDX SBOM..."
	@cyclonedx-gomod mod -json -output $(DIST_DIR)/sbom.cdx.json .
	@echo "SBOM written to $(DIST_DIR)/sbom.cdx.json"

# NB: no build dependency on purpose — this reads the already-built artifacts in
# $(DIST_DIR) so the formula checksums match the tarballs that were uploaded to
# the release. Run release-checksums (or release) first. Rebuilding here would
# regenerate the tarballs (tar/gzip embed mtimes) and produce mismatched sha256s.
release-formula:
	@echo "Generating homebrew/ticket.rb for v$(VERSION)..."
	@for f in $(RELEASE_TARBALLS); do \
		if [ ! -f "$$f" ]; then \
			echo "Missing release artifact: $$f"; \
			exit 1; \
		fi; \
	done
	@darwin_arm64=$$(awk '/ tk_$(VERSION)_darwin_arm64.tar.gz$$/{print $$1}' $(DIST_DIR)/checksums.txt); \
	 darwin_amd64=$$(awk '/ tk_$(VERSION)_darwin_amd64.tar.gz$$/{print $$1}' $(DIST_DIR)/checksums.txt); \
	 linux_amd64=$$(awk '/ tk_$(VERSION)_linux_amd64.tar.gz$$/{print $$1}' $(DIST_DIR)/checksums.txt); \
	 linux_arm64=$$(awk '/ tk_$(VERSION)_linux_arm64.tar.gz$$/{print $$1}' $(DIST_DIR)/checksums.txt); \
	 if [ -z "$$darwin_arm64" ] || [ -z "$$darwin_amd64" ] || [ -z "$$linux_amd64" ] || [ -z "$$linux_arm64" ]; then \
		echo "Missing release checksums in $(DIST_DIR)/checksums.txt"; \
		exit 1; \
	 fi; \
	 sed \
		-e "s/__VERSION__/$(VERSION)/g" \
		-e "s/__DARWIN_ARM64_SHA256__/$$darwin_arm64/g" \
		-e "s/__DARWIN_AMD64_SHA256__/$$darwin_amd64/g" \
		-e "s/__LINUX_AMD64_SHA256__/$$linux_amd64/g" \
		-e "s/__LINUX_ARM64_SHA256__/$$linux_arm64/g" \
		 homebrew/ticket.rb.tmpl > homebrew/ticket.rb
	@echo "Formula written to homebrew/ticket.rb"

homebrew: release-formula
	@echo "Updating homebrew tap..."
	@TAP_DIR=$$(mktemp -d) && \
		trap "rm -rf $$TAP_DIR" EXIT && \
		gh repo clone $(TAP_REPO) "$$TAP_DIR" && \
		cp homebrew/ticket.rb "$$TAP_DIR/Formula/ticket.rb" && \
		if [ -z "$$(git -C "$$TAP_DIR" status --porcelain -- Formula/ticket.rb)" ]; then \
			echo "Homebrew tap already up to date."; \
			exit 0; \
		fi && \
		git -C "$$TAP_DIR" add Formula/ticket.rb && \
		git -C "$$TAP_DIR" commit -m "ticket $(VERSION)" && \
		git -C "$$TAP_DIR" push
	@echo "Homebrew tap updated."

release-publish: release-build release-checksums release-sbom
	@if gh release view $(RELEASE_TAG) --repo $(DIST_REPO) >/dev/null 2>&1; then \
		echo "Release $(RELEASE_TAG) already exists; aborting."; \
		exit 1; \
	fi
	@echo "Creating GitHub release $(RELEASE_TAG) on $(DIST_REPO)..."
	@gh release create $(RELEASE_TAG) \
		--repo $(DIST_REPO) \
		--title "ticket v$(VERSION)" \
		--notes "Release v$(VERSION)" \
		$(DIST_DIR)/tk_$(VERSION)_darwin_arm64.tar.gz \
		$(DIST_DIR)/tk_$(VERSION)_darwin_amd64.tar.gz \
		$(DIST_DIR)/tk_$(VERSION)_linux_amd64.tar.gz \
		$(DIST_DIR)/tk_$(VERSION)_linux_arm64.tar.gz \
		$(DIST_DIR)/checksums.txt \
		$(DIST_DIR)/sbom.cdx.json
	@echo "Release $(RELEASE_TAG) published."
	@$(MAKE) homebrew
	@echo ""
	@echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
	@echo "  v$(VERSION) released"
	@echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
	@echo ""
	@echo "  Install with:"
	@echo "    brew install simonski/tap/ticket"
	@echo ""

release-commit:
	@echo "Committing release $(RELEASE_TAG)..."
	@git add cmd/tk/VERSION internal/ticket/openapi.json homebrew/ticket.rb
	@if git diff --cached --quiet; then \
		echo "No release files changed; nothing to commit."; \
	else \
		git commit -m "Release $(RELEASE_TAG)" && \
		git push; \
	fi

# Full end-to-end release. Each step runs as a recursive sub-make so that
# $(VERSION) (expanded at parse time) is re-read from cmd/tk/VERSION AFTER the
# bump — otherwise publish would reuse the old, already-released version.
release:
	@$(MAKE) release-prepare
	@$(MAKE) release-publish
	@$(MAKE) release-commit

# ─── docker ───────────────────────────────────────────────────────────────────

docker:
	DOCKER_BUILDKIT=1 docker build -t ticket:$(VERSION) -t ticket:latest .

docker-push: docker
	docker tag ticket:$(VERSION) $(GHCR_IMAGE):$(VERSION)
	docker tag ticket:latest $(GHCR_IMAGE):latest
	docker push $(GHCR_IMAGE):$(VERSION)
	docker push $(GHCR_IMAGE):latest

# publish bumps the version (and syncs openapi.yaml), builds and pushes the
# image for that version, then commits the version files. Bumping lives here —
# not in build — so the version only advances when we actually publish.
# Each step is a separate $(MAKE) so $(VERSION) is re-read after the bump.
publish:
	@$(MAKE) release-prepare
	@$(MAKE) docker-push
	@$(MAKE) release-commit

docker-up:
	docker compose --env-file deploy/.env -f deploy/compose.yaml up -d

docker-down:
	docker compose --env-file deploy/.env -f deploy/compose.yaml down

# ─── clean ────────────────────────────────────────────────────────────────────

clean:
	@rm -rf bin

install: build
	cp ./bin/tk $$(go env GOPATH)/bin/tk

dev:
	# prints out the commands needed to put this repo into local ticket dev mode
	@echo ""
	@echo "Run the following:\n"
	@echo "./bin/tk server"
	@echo "./bin/tk login"
	@echo "./bin/tk project new TKT Ticket"
	@echo "\nAnd you are now in a position to extend ticket itself.\n"


deploy: build-linux
	@echo "Deploying assets to exe.dev..."
	@if [ -z "$(EXE_DEV_URL)" ]; then \
		echo "Error: EXE_DEV_URL environment variable not set"; \
		echo "Usage: EXE_DEV_URL=user@host make deploy"; \
		exit 1; \
	fi
	@echo "Copying deploy bundle and tk binary to $(EXE_DEV_URL):~/"
	@scp deploy/compose.yaml deploy/env.template deploy/README.md deploy/Makefile $(EXE_DEV_URL):~/
	@scp bin/tk-linux $(EXE_DEV_URL):~/tk
	@echo ""
	@echo "✓ Deployed to $(EXE_DEV_URL):~/"
	@echo ""
	@echo "Next steps on remote server:"
	@echo "  ssh $(EXE_DEV_URL)"
	@echo "  make setup   # creates .env, pre-owns ./data"
	@echo "  \$$EDITOR .env  # set TICKET_UID, TICKET_GID and TICKET_URL"
	@echo "  make up"
	@echo ""
	@echo "Pull and restart the Ticket container to apply a new release."
