# SPDX-License-Identifier: MPL-2.0
#
# Development tasks. Only Docker is required on the host: Go and Node run in
# the official images, with caches in ./.cache.

GO_IMAGE   ?= golang:1.27
NODE_IMAGE ?= node:26-alpine
LINT_IMAGE ?= golangci/golangci-lint:v2.15.0
PLAYWRIGHT_IMAGE ?= mcr.microsoft.com/playwright:v1.65.2-noble
IMAGE      ?= gomnom:dev
# Explicit packages: web/node_modules can contain stray Go files.
PKGS       := ./api/... ./cmd/... ./internal/... ./seed/...

UIDGID     := $(shell id -u):$(shell id -g)
DOCKER_GO   = docker run --rm -u "$(UIDGID)" -e HOME=/tmp \
	-e GOCACHE=/src/.cache/go-build -e GOMODCACHE=/src/.cache/go-mod -e GOFLAGS=-buildvcs=false \
	-v "$(CURDIR)":/src -w /src $(GO_IMAGE)
DOCKER_NODE = docker run --rm -u "$(UIDGID)" -e HOME=/tmp -e npm_config_cache=/src/.cache/npm \
	-v "$(CURDIR)":/src -w /src/web $(NODE_IMAGE)

.PHONY: help check spdx test vet fmt lint vuln generate tidy \
	web-install web-gen web-build web-test web-lint web-typecheck api-lint \
	build up down logs e2e backup clean nutrition-data

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-14s %s\n", $$1, $$2}'

check: spdx vet lint test vuln web-lint web-typecheck web-test api-lint drift ## everything CI runs except e2e and the image

spdx: ## check license headers
	./scripts/check-spdx.sh

test: ## Go tests with the race detector
	$(DOCKER_GO) go test -race -count=1 $(PKGS)

vet: ## gofmt check and go vet
	$(DOCKER_GO) sh -c 'test -z "$$(gofmt -l $$(git ls-files "*.go" 2>/dev/null || find . -name "*.go" -not -path "./.cache/*"))" || { gofmt -l .; exit 1; }; go vet $(PKGS)'

fmt: ## format Go code
	$(DOCKER_GO) gofmt -w cmd internal api

lint: ## golangci-lint
	docker run --rm -u "$(UIDGID)" -e HOME=/tmp -e GOCACHE=/src/.cache/go-build -e GOMODCACHE=/src/.cache/go-mod \
		-e GOLANGCI_LINT_CACHE=/src/.cache/golangci -v "$(CURDIR)":/src -w /src $(LINT_IMAGE) golangci-lint run $(PKGS)

vuln: ## govulncheck against the Go vulnerability database
	$(DOCKER_GO) go tool govulncheck $(PKGS)

generate: ## regenerate Go server code from api/openapi.yaml
	$(DOCKER_GO) go generate $(PKGS)

tidy: ## go mod tidy
	$(DOCKER_GO) go mod tidy

web-install: ## npm ci
	$(DOCKER_NODE) npm ci

web-gen: ## regenerate the TypeScript API types
	$(DOCKER_NODE) npm run gen

web-build: ## build the PWA into web/dist
	$(DOCKER_NODE) npm run build

web-test: ## frontend unit tests
	$(DOCKER_NODE) npm test

web-lint: ## eslint
	$(DOCKER_NODE) npm run lint

web-typecheck: ## vue-tsc
	$(DOCKER_NODE) npm run typecheck

api-lint: ## lint the OpenAPI document
	$(DOCKER_NODE) npm run lint:api

drift: generate web-gen ## fail if generated code differs from the committed one
	git diff --exit-code -- internal/httpapi/api.gen.go web/src/api/schema.d.ts

build: ## build the container image
	docker build --build-arg VERSION=dev-$$(git rev-parse --short HEAD) -t $(IMAGE) .

up: ## start with docker compose (builds from source)
	docker compose up -d --build

down: ## stop docker compose
	docker compose down

logs: ## follow the server log
	docker compose logs -f gomnom

e2e: build ## browser tests against the built image (UI on and off)
	IMAGE=$(IMAGE) PLAYWRIGHT_IMAGE=$(PLAYWRIGHT_IMAGE) ./scripts/e2e.sh

backup: ## consistent backup of the compose database into ./backup
	mkdir -p backup
	name=gomnom-$$(date +%Y%m%d-%H%M%S).db && \
	docker compose exec gomnom /gomnom backup /data/backups/$$name && \
	cp volumes/gomnom/backups/$$name backup/$$name && echo "backup/$$name"

clean: ## remove build output and caches
	rm -rf .cache web/dist web/node_modules web/test-results web/playwright-report

NUTRITION_CACHE := .cache/nutrition
USDA_SR_ZIP := https://fdc.nal.usda.gov/fdc-datasets/FoodData_Central_sr_legacy_food_csv_2018-04.zip
USDA_FF_ZIP := https://fdc.nal.usda.gov/fdc-datasets/FoodData_Central_foundation_food_csv_2026-10-29.zip
BLS_ZIP     := https://www.blsdb.de/assets/uploads/BLS_4_0_2025_DE.zip

nutrition-data: ## rebuild seed/nutrition.csv from USDA FoodData Central and BLS 4.0
	mkdir -p $(NUTRITION_CACHE)
	cd $(NUTRITION_CACHE) && \
	  { test -d usda-sr || { curl -fsSL -o sr.zip $(USDA_SR_ZIP) && unzip -q -o sr.zip && mv FoodData_Central_sr_legacy_food_csv_* usda-sr; }; } && \
	  { test -d usda-ff || { curl -fsSL -o ff.zip $(USDA_FF_ZIP) && unzip -q -o ff.zip && mv FoodData_Central_foundation_food_csv_* usda-ff; }; } && \
	  { test -f bls.xlsx || { curl -fsSL -o bls.zip $(BLS_ZIP) && unzip -q -o -j bls.zip '*Daten*.xlsx' && mv BLS_4_0_Daten_*.xlsx bls.xlsx; }; }
	$(DOCKER_GO) go run ./cmd/nutrition-build -usda-sr $(NUTRITION_CACHE)/usda-sr -usda-ff $(NUTRITION_CACHE)/usda-ff -bls $(NUTRITION_CACHE)/bls.xlsx
