GO ?= go

.PHONY: all build test race verify fmt-check

all: build

build:
	$(GO) build -buildvcs=false -trimpath -o minio .

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

fmt-check:
	@files="$$(gofmt -l main.go cmd internal)" && { test -z "$$files" || { printf 'Run gofmt on these files\n%s\n' "$$files"; exit 1; }; }

verify: fmt-check
	$(GO) mod verify
	$(GO) mod tidy -diff
	$(GO) vet ./...
	$(GO) test ./...
	$(GO) build -buildvcs=false ./...
