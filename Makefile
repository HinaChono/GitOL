SHELL := /bin/bash
GO ?= go
PNPM ?= pnpm
VERSION ?= $(shell sed -n 's/.*Version = "\([^"]*\)".*/\1/p' internal/version/version.go | head -n 1)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X github.com/HinaChono/GitOL/internal/version.Version=$(VERSION) -X github.com/HinaChono/GitOL/internal/version.Commit=$(COMMIT) -X github.com/HinaChono/GitOL/internal/version.Date=$(BUILD_DATE)

.PHONY: bootstrap deps web-install web-build web-test web-lint build test test-race integration e2e lint docker clean

bootstrap: deps web-install

deps:
	$(GO) mod download

web-install:
	cd web && $(PNPM) install --frozen-lockfile

web-build:
	cd web && $(PNPM) build

web-dev:
	cd web && $(PNPM) dev

web-test:
	cd web && $(PNPM) test

web-lint:
	cd web && $(PNPM) lint && $(PNPM) typecheck

build: web-build
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/gitol ./cmd/gitol

build-go:
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/gitol ./cmd/gitol

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

integration:
	$(GO) test -tags=integration ./tests/integration/...

e2e: build
	cd web && $(PNPM) exec playwright test --config ../tests/e2e/playwright.config.ts

lint:
	$(GO) vet ./...
	cd web && $(PNPM) lint && $(PNPM) typecheck

docker:
	docker build -t gitol:$(VERSION) .

clean:
	rm -rf bin web/dist/*
	touch web/dist/.gitkeep
