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
	cd services && if [ -z "$$($(RUN) go list ./...)" ]; then echo "no Go packages yet"; exit 0; fi; \
		$(RUN) go vet ./... && $(RUN) go test ./...

test-py:
	cd jobs && $(RUN) uv run --frozen pytest -q

test-infra:
	cd infra && $(RUN) npx tsc --noEmit && $(RUN) npx jest
