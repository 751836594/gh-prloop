BINARY  := gh-prloop
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/751836594/gh-prloop/cmd/prloop.Version=$(VERSION)

.PHONY: help fmt fmt-check vet lint test cover build check hooks install clean

help:
	@echo "Targets:"
	@echo "  make check      Run fmt-check, vet, golangci-lint (if installed), test, and build"
	@echo "  make test       Run unit tests with race detector"
	@echo "  make cover      Show per-package test coverage"
	@echo "  make fmt        Format all Go source files with gofmt"
	@echo "  make lint       Run fmt-check, go vet, and golangci-lint (if installed)"
	@echo "  make build      Build $(BINARY) binary (injecting VERSION=$(VERSION))"
	@echo "  make hooks      Activate git pre-commit hook from .githooks/"
	@echo "  make install    Install $(BINARY) into GOPATH/bin"
	@echo "  make clean      Remove built binary and coverage artifacts"

fmt:
	gofmt -w .

fmt-check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		echo "Files need gofmt:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi

vet:
	go vet ./...

lint: fmt-check vet
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	else \
		echo "golangci-lint not installed; skipped (ran fmt-check + go vet)"; \
	fi

test:
	go test -race -count=1 ./...

cover:
	go test -cover ./...

build:
	go build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) .

check: lint test build

hooks:
	git config core.hooksPath .githooks
	@echo "Installed git hooks from .githooks/"

install:
	go install -trimpath -ldflags="$(LDFLAGS)" .

clean:
	rm -f $(BINARY) coverage.out
