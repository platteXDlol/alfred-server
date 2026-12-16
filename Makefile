# Version baked into the binary; CI and releases pass VERSION=x.y.z.
VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)
# Image target for `make release` (Zot in the LAN).
IMAGE ?= zot.lab.homelab/alfred/alfred-server
# Source of the pinned contract (api/openapi.yaml); its info.version is the pinned version.
PROTOCOL_URL := https://raw.githubusercontent.com/platteXDlol/alfred-protocol

.PHONY: check build test vet lint release contract contract-check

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

## contract: replace api/openapi.yaml with alfred-protocol's tag vVERSION
contract:
	@echo "$(VERSION)" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$$' || { echo "usage: make contract VERSION=x.y.z"; exit 1; }
	curl -sSfL -o api/openapi.yaml $(PROTOCOL_URL)/v$(VERSION)/openapi.yaml
	@echo "Now set httpapi.ProtocolVersion to $(VERSION) and run make check."

## contract-check: api/openapi.yaml is byte-identical to the tag it claims (needs network)
contract-check:
	@v=$$(sed -n 's/^  version: //p' api/openapi.yaml); \
	curl -sSfL $(PROTOCOL_URL)/v$$v/openapi.yaml | cmp -s - api/openapi.yaml \
	  && echo "api/openapi.yaml matches alfred-protocol v$$v" \
	  || { echo "api/openapi.yaml differs from alfred-protocol v$$v – run make contract VERSION=$$v"; exit 1; }
