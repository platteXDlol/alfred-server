# Version baked into the binary; CI and releases pass VERSION=x.y.z.
VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)
# Image target for `make release` (Zot in the LAN).
IMAGE ?= 192.168.1.30:5000/alfred/alfred-server

.PHONY: check build test vet lint release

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

## release: build the image and push VERSION + latest (needs `docker login` to the registry)
release:
	@echo "$(VERSION)" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$$' || { echo "usage: make release VERSION=x.y.z"; exit 1; }
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION) -t $(IMAGE):latest .
	docker push $(IMAGE):$(VERSION)
	docker push $(IMAGE):latest
