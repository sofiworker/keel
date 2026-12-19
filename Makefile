GO ?= go
PKGS ?= ./...
TESTFLAGS ?=
VETFLAGS ?=
BENCHFLAGS ?= -bench=. -benchmem
GOLANGCI_LINT ?= golangci-lint
GOFMT ?= gofmt

.DEFAULT_GOAL := help

.PHONY: help fmt fmt-check vet test test-race test-cover test-integration lint tidy check check-adapters check-cross check-matrix ci all

help:
	@echo "Available targets:"
	@echo "  make fmt         Format Go code with go fmt"
	@echo "  make fmt-check   Check formatting (requires Go 1.27+ gofmt for net/http files with //go:build go1.27)"
	@echo "  make vet         Run go vet"
	@echo "  make test        Run unit tests"
	@echo "  make test-race   Run unit tests with the race detector"
	@echo "  make test-cover       Run unit tests and write coverage.out"
	@echo "  make test-integration Run tests with -tags=integration and report skipped tests"
	@echo "  make lint             Run golangci-lint"
	@echo "  make tidy             Run go mod tidy"
	@echo "  make check            Run fmt, vet, and test"
	@echo "  make check-adapters   Check each optional otel backend module"
	@echo "  make check-cross      Vet and compile tests across supported OS/ARCH targets"
	@echo "  make check-matrix     Run root, adapter, and cross-compile matrix checks"
	@echo "  make ci               Run vet and test without modifying files"

fmt:
	$(GO) fmt $(PKGS)

fmt-check:
	@test -z "$$($(GOFMT) -l .)" || (echo "unformatted files:"; $(GOFMT) -l .; exit 1)

vet:
	$(GO) vet $(VETFLAGS) $(PKGS)

test:
	$(GO) test $(TESTFLAGS) $(PKGS)

test-race:
	$(GO) test -race $(TESTFLAGS) $(PKGS)

test-cover:
	$(GO) test -coverprofile=coverage.out $(TESTFLAGS) $(PKGS)
	$(GO) tool cover -func=coverage.out

test-integration:
	@tmp=$$(mktemp); \
	trap 'rm -f "$$tmp"' EXIT; \
	$(GO) test -tags=integration -json $(TESTFLAGS) $(PKGS) > "$$tmp"; \
	status=$$?; \
	$(GO) run ./scripts/checkskips -input "$$tmp"; \
	exit $$status

lint:
	$(GOLANGCI_LINT) run $(PKGS)

tidy:
	$(GO) mod tidy

check: fmt vet test

check-adapters:
	$(MAKE) -C otel/adapters/otel -f ../../../Makefile check PKGS=./...
	$(MAKE) -C otel/adapters/prometheus -f ../../../Makefile check PKGS=./...
	$(MAKE) -C otel/adapters/otlp -f ../../../Makefile check PKGS=./...
	$(MAKE) -C otel/adapters/otelprometheus -f ../../../Makefile check PKGS=./...

check-cross:
	sh ./scripts/test_matrix.sh --cross-only

check-matrix:
	sh ./scripts/test_matrix.sh

ci: vet test

all: check
