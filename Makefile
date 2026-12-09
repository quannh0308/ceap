SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c
MAKEFLAGS += --no-print-directory

RUN := mise exec --

.PHONY: setup check test-go test-py test-infra

setup:
	mise install
	cd services && $(RUN) go mod download
	cd jobs && $(RUN) uv sync --frozen
	$(RUN) npm ci

check: test-go test-py test-infra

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
