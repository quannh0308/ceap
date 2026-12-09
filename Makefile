SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c
MAKEFLAGS += --no-print-directory

RUN := mise exec --

STAGE ?=
STAGE_RULE := ^[a-z][a-z0-9]{1,7}$$
CDK := cd infra && $(RUN) npx cdk -c stage=$(STAGE)
STACKS = ceap-$(STAGE)-foundation ceap-$(STAGE)-data ceap-$(STAGE)-control

.PHONY: setup check test-go test-py test-infra test-make stage-check deploy destroy

setup:
	mise install
	cd services && $(RUN) go mod download
	cd jobs && $(RUN) uv sync --frozen
	$(RUN) npm ci

check: test-go test-py test-infra test-make

test-go:
	cd services && $(RUN) golangci-lint run ./...
	cd services && $(RUN) ./scripts/lint-selftest.sh
	cd services && $(RUN) ./scripts/coverage.sh

test-py:
	cd jobs && $(RUN) uv run --frozen ruff check .
	cd jobs && $(RUN) uv run --frozen ruff format --check .
	cd jobs && $(RUN) uv run --frozen mypy
	cd jobs && $(RUN) uv run --frozen pytest -q

test-infra:
	cd infra && $(RUN) npx eslint .
	cd infra && $(RUN) npx tsc --noEmit
	cd infra && $(RUN) npx jest

test-make:
	./scripts/test-make.sh

stage-check:
	@if ! [[ "$(STAGE)" =~ $(STAGE_RULE) ]]; then \
		echo "STAGE '$(STAGE)' is invalid: it must match $(STAGE_RULE)" >&2; exit 2; fi

deploy: stage-check
	$(CDK) deploy --require-approval never $(STACKS)

destroy: stage-check
	$(CDK) destroy --force $(STACKS)
