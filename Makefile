# Version baked into the binary; CI and releases pass VERSION=x.y.z.
VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: check build test vet lint

## check: everything CI runs
check: vet lint test build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/alfred-server ./cmd/alfred-server

test:
	go test -race ./...

vet:
	go vet ./...

lint:
	golangci-lint run
