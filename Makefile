SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c
MAKEFLAGS += --no-print-directory

RUN := mise exec --
RAW_DIR := data/raw

STAGE ?=
SCENARIO ?=
SMOKE_TEST_ask := TestLiveRunOfReviewRequestAsksAndCapturesAnAnswer
SMOKE_TEST_readout := TestReadoutOfCatalogFillAndReviewRequest
SMOKE_TEST_mcp := TestMCPToolsOverHTTP
SMOKE_TEST_train := TestTrainingOfResponsePropensity
SMOKE_TEST_fix := TestDataFixRerunsTheMissingPartition
SMOKE_TEST_route := TestDataFixRoutesAGapOnceWithItsRowCounts
SMOKE_TEST_connector := TestCSVURLConnectorBringsACSVToReady
SMOKE_TEST_connectorfull := TestCSVURLConnectorPullsTheFullFileThroughTheQueue
SMOKE_TEST_appstore := TestAppStoreInstallEnableAndUninstall
SMOKE_RUN = $(if $(SCENARIO),-run '^$(SMOKE_TEST_$(SCENARIO))$$',)
STAGE_RULE := ^[a-z][a-z0-9]{1,7}$$
VERSION ?= $(shell git rev-parse --short HEAD)
CDK := cd infra && $(RUN) npx cdk -c stage=$(STAGE) -c version=$(VERSION)
STACKS = ceap-$(STAGE)-web ceap-$(STAGE)-foundation ceap-$(STAGE)-data ceap-$(STAGE)-control ceap-$(STAGE)-ml
REGION = $$(node -p "require('$(CURDIR)/infra/stages/$(STAGE).json').region")
WEB_URL = $$(aws cloudformation describe-stacks --region $(REGION) --stack-name ceap-$(STAGE)-web \
	--query "Stacks[0].Outputs[?OutputKey=='WebUrl'].OutputValue" --output text)
POOL_ID = $$(aws cloudformation describe-stacks --region $(REGION) --stack-name ceap-$(STAGE)-foundation \
	--query "Stacks[0].Outputs[?OutputKey=='UserPoolId'].OutputValue" --output text)

.PHONY: login log-bench org-move org-models audit-index demo-record load-run data fixtures setup check test-files test-go test-py test-infra test-make test-web build-web web-demo test-e2e e2e-dev web-screenshots stage-check deploy destroy admin build-lambdas generate smoke mcp-local

setup:
	mise install
	cd services && $(RUN) go mod download
	cd jobs && $(RUN) uv sync --frozen
	$(RUN) npm ci
	cd web && $(RUN) npm ci

check: test-files test-go test-py test-infra test-make test-web test-e2e

build-lambdas:
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/api/bootstrap ./cmd/api
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/proposer/bootstrap ./cmd/proposer
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/arbiter/bootstrap ./cmd/arbiter
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/executor/bootstrap ./cmd/executor
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/mcp/bootstrap ./cmd/mcp
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/scorer/bootstrap ./cmd/scorer
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/worker/bootstrap ./cmd/worker
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/installer/bootstrap ./cmd/installer
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/copier/bootstrap ./cmd/copier
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/gate/bootstrap ./cmd/gate
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/heavy-query/bootstrap ./cmd/heavyquery
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/catchup/bootstrap ./cmd/catchup
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/upload-proof/bootstrap ./cmd/uploadproof
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/dev-login/bootstrap ./cmd/devlogin
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/costcheck/bootstrap ./cmd/costcheck
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/blockrun/bootstrap ./cmd/blockrun
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/recipe-events/bootstrap ./cmd/recipeevents
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/smroles/bootstrap ./cmd/smroles
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/endpoints/bootstrap ./cmd/endpoints
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/registrysync/bootstrap ./cmd/registrysync
	cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
		-o build/resourcecheck/bootstrap ./cmd/resourcecheck
	for id in slack-ask github-route csv-url-connector rag-enrich log-connector; do \
		(cd services && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(RUN) go build -tags lambda.norpc -trimpath \
			-o build/app-bin/$$id/bootstrap ./cmd/app-$$id) && \
		mkdir -p services/build/apps/$$id && rm -f services/build/apps/$$id/handler.zip && \
		(cd services/build/app-bin/$$id && zip -q -X ../../apps/$$id/handler.zip bootstrap); \
	done

login: stage-check
	cd services && $(RUN) go build -trimpath -o build/ceap ./cmd/ceap
	@aws secretsmanager get-secret-value --region $(REGION) --secret-id ceap/$(STAGE)/admin-login --query SecretString --output text \
		| jq -r '"\(.short_user // .username)\n\(.short_password // .password)"' | AWS_REGION=$(REGION) services/build/ceap login --stage $(STAGE)

mcp-local: stage-check
	cd services && $(RUN) go build -trimpath -o build/ceap-mcp ./cmd/mcp
	@echo "add this stdio server to your agent: services/build/ceap-mcp --stdio --stage $(STAGE)"

generate:
	cd services/internal/platform/api/gen && $(RUN) go tool oapi-codegen -config oapi-codegen.yaml ../../../../../api/openapi.yaml
	cd services/internal/platform/client/gen && $(RUN) go tool oapi-codegen -config oapi-codegen.yaml ../../../../../api/openapi.yaml
	cd services/internal/platform/mcp && $(RUN) go generate .
	cd services/internal/platform/access && $(RUN) go generate .
	cd web && $(RUN) npm run --silent generate

fixtures:
	cd jobs && $(RUN) uv run --frozen python -m ceap_jobs.data fixtures ../fixtures

data: stage-check
	cd jobs && $(RUN) uv run --frozen python -m ceap_jobs.data online-retail ../$(RAW_DIR)
	cd services && $(RUN) go run ./cmd/ceap dataset upload ../$(RAW_DIR)/online_retail.csv --id online_retail --stage $(STAGE)

test-go:
	cd services && $(RUN) ./scripts/check-generated.sh
	cd services && $(RUN) golangci-lint run ./...
	cd services && $(RUN) go vet -tags smoke ./smoke/...
	cd services && $(RUN) ./scripts/lint-selftest.sh
	cd services && $(RUN) ./scripts/coverage.sh
	cd services && $(RUN) go test -run TestIncidentEvaluationSet -v ./internal/platform/agent/ | grep 'incident hit rate'

test-py:
	cd jobs && $(RUN) uv run --frozen ruff check .
	cd jobs && $(RUN) uv run --frozen ruff format --check .
	cd jobs && $(RUN) uv run --frozen mypy
	cd jobs && $(RUN) uv run --frozen pytest -q

build-web:
	cd web && $(RUN) npx vite build --logLevel warn
	$(RUN) node web/scripts/aws-icons.mjs web/dist/aws-icons
	@if grep -rlE 'demo-secret-shown-once|setupWorker|mockServiceWorker' web/dist >/dev/null; then \
		echo "web/dist contains the demo mock handlers" >&2; exit 1; fi

CEAP_CHROMIUM_PATH ?= $(lastword $(wildcard $(HOME)/.cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell))

test-e2e:
	cd web && CEAP_CHROMIUM_PATH="$(CEAP_CHROMIUM_PATH)" $(RUN) npx playwright test --reporter=line

e2e-dev: stage-check
	@if [ -z "$${CEAP_SMOKE_EMAIL:-}" ] || [ -z "$${CEAP_SMOKE_PASSWORD:-}" ]; then \
		echo "e2e-dev skipped: set CEAP_SMOKE_EMAIL and CEAP_SMOKE_PASSWORD"; exit 0; fi
	cd web && CEAP_E2E_URL="$(WEB_URL)" CEAP_CHROMIUM_PATH="$(CEAP_CHROMIUM_PATH)" $(RUN) npx playwright test -c playwright.dev.config.ts --reporter=line

web-screenshots:
	$(RUN) node web/scripts/aws-icons.mjs web/demo-public/aws-icons
	cd web && CEAP_CHROMIUM_PATH="$(CEAP_CHROMIUM_PATH)" CEAP_SCREENSHOTS=1 $(RUN) npx playwright test --reporter=line -g "screenshots|retail bank tour"

demo-record: stage-check
	@if [ -z "$${CEAP_SMOKE_PAYSIM_DATASET:-}" ]; then echo "CEAP_SMOKE_PAYSIM_DATASET is required" >&2; exit 2; fi
	cd services && AWS_REGION=$(REGION) CEAP_SMOKE_STAGE=$(STAGE) CEAP_DEMO_RECORD=$(CURDIR)/web/src/demo/paysim.json $(RUN) go test -tags smoke -count=1 -timeout 30m -run TestRecordFraudCheckDemo ./smoke/...

web-demo:
	cd web && $(RUN) npx vite --mode demo --host 127.0.0.1 --port 5173 --strictPort

test-infra: build-lambdas build-web
	cd infra && $(RUN) npx eslint .
	cd infra && $(RUN) npx tsc --noEmit
	cd infra && tmp=$$(mktemp -d) && TMPDIR=$$tmp $(RUN) npx jest --maxWorkers=2 && left=$$(find $$tmp -mindepth 1 -maxdepth 2 -name 'cdk.out*' -print -quit) && rm -rf $$tmp && \
		{ [ -z "$$left" ] || { echo "infra tests left synth folders behind: $$left" >&2; exit 1; }; }
	cd infra && $(RUN) npx cdk synth -q -c stage=example > /dev/null

test-web:
	cd web && $(RUN) npx openapi-typescript ../api/openapi.yaml -o node_modules/.ceap-schema.ts --silent
	cd web && diff -q node_modules/.ceap-schema.ts src/api/schema.ts || { echo "web/src/api/schema.ts is stale: run make generate" >&2; exit 1; }
	cd web && $(RUN) npx eslint .
	cd web && $(RUN) npx tsc --noEmit
	cd web && $(RUN) npx vitest run --coverage --maxWorkers=2

log-bench:
	cd jobs && $(RUN) uv run python -m ceap_jobs.logmine.bench ../$(RAW_DIR)/loghub

test-make:
	./scripts/test-make.sh

test-files:
	./scripts/check-files.sh
	./scripts/check-docs.sh

stage-check:
	@if ! [[ "$(STAGE)" =~ $(STAGE_RULE) ]]; then \
		echo "STAGE '$(STAGE)' is invalid: it must match $(STAGE_RULE)" >&2; exit 2; fi

deploy: stage-check build-lambdas build-web
	$(CDK) deploy --require-approval never $(STACKS)

destroy: stage-check
	$(CDK) destroy --force $(STACKS)

smoke: stage-check
	@if [ -z "$${CEAP_SMOKE_EMAIL:-}" ] || [ -z "$${CEAP_SMOKE_PASSWORD:-}" ]; then \
		echo "CEAP_SMOKE_EMAIL and CEAP_SMOKE_PASSWORD are required" >&2; exit 2; fi
	cd services && AWS_REGION=$(REGION) CEAP_SMOKE_STAGE=$(STAGE) $(RUN) go test -tags smoke -count=1 -timeout 90m $(SMOKE_RUN) ./smoke/...
	cd web && CEAP_E2E_URL="$(WEB_URL)" CEAP_CHROMIUM_PATH="$(CEAP_CHROMIUM_PATH)" $(RUN) npx playwright test -c playwright.dev.config.ts --reporter=line

ROWS ?= 10000000
LOAD_FILE := $(RAW_DIR)/synthetic.csv

load-run: stage-check
	@if [ -z "$${CEAP_SMOKE_EMAIL:-}" ] || [ -z "$${CEAP_SMOKE_PASSWORD:-}" ]; then \
		echo "CEAP_SMOKE_EMAIL and CEAP_SMOKE_PASSWORD are required" >&2; exit 2; fi
	cd jobs && $(RUN) uv run --frozen python -m ceap_jobs.data synthetic ../$(LOAD_FILE) --rows $(ROWS)
	cd services && AWS_REGION=$(REGION) CEAP_SMOKE_STAGE=$(STAGE) CEAP_LOAD_FILE=$(CURDIR)/$(LOAD_FILE) $(RUN) go test -tags smoke -count=1 \
		-timeout 180m -run '^TestLoadRunOfALargeCatalog$$' -v ./smoke/...

org-move: stage-check
	cd services && AWS_REGION=$(REGION) $(RUN) go run ./cmd/orgmove --stage $(STAGE) --pool $(POOL_ID) \
		$(if $(DRY),--dry-run,) $(if $(TABLE),--table $(TABLE),) $(if $(NAME),--name "$(NAME)",)

org-models: stage-check
	cd services && AWS_REGION=$(REGION) $(RUN) go run ./cmd/orgmove --stage $(STAGE) --models $(if $(DRY),--dry-run,) $(if $(TABLE),--table $(TABLE),)

audit-index: stage-check
	cd services && AWS_REGION=$(REGION) $(RUN) go run ./cmd/auditcopy --stage $(STAGE) --index

admin: stage-check
	@if [ -z "$(EMAIL)" ]; then echo "EMAIL is required: make admin STAGE=dev EMAIL=you@example.com" >&2; exit 2; fi
	aws cognito-idp admin-create-user --region $(REGION) --user-pool-id $(POOL_ID) --username "$(EMAIL)" \
		--user-attributes Name=email,Value="$(EMAIL)" Name=email_verified,Value=true \
		--desired-delivery-mediums EMAIL
	aws cognito-idp admin-add-user-to-group --region $(REGION) --user-pool-id $(POOL_ID) --username "$(EMAIL)" \
		--group-name approvers
