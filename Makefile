MODULE  := github.com/zhangmanman/x-monitor
VERSION ?= $(shell git describe --tags --abbrev=0 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION) -X $(MODULE)/internal/version.Commit=$(COMMIT)

.PHONY: build test fmt lint clean

build:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/x-monitor ./cmd/x-monitor

test:
	go test ./... -race

fmt:
	gofmt -w .

lint:
	go vet ./...

clean:
	rm -rf bin dist
