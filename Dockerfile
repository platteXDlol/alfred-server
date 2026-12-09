# syntax=docker/dockerfile:1

# Build stage: compile a static binary (no CGO, so it runs on distroless/static).
FROM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
# Own layer, so dependency downloads stay cached while only code changes.
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/alfred-server ./cmd/alfred-server
# Empty data dir; the final image has no shell to create it.
RUN mkdir -p /out/data

# Final stage: no shell, no package manager, runs as non-root (uid 65532).
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/alfred-server /alfred-server
# Owned by nonroot (65532); a new named volume on /data inherits this ownership.
COPY --from=build --chown=65532:65532 --chmod=700 /out/data /data
ENV ALFRED_DATA_DIR=/data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/alfred-server"]
