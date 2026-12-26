SHELL := /bin/sh
GO ?= go
GOCACHE ?= $(CURDIR)/.cache/go-build
export GOCACHE

.PHONY: test build vet

test:
	$(GO) test ./...

build:
	$(GO) build -o bin/sparq-tool ./cmd/sparq-tool
	$(GO) build -o bin/st ./cmd/st

vet:
	$(GO) vet ./...
