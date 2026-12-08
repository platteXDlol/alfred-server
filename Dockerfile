# syntax=docker/dockerfile:1

# Build stage: compile a static binary (no CGO, so it runs on distroless/static).
FROM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod ./
# go.sum joins this COPY once there are dependencies; this layer caches downloads.
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/alfred-server ./cmd/alfred-server

# Final stage: no shell, no package manager, runs as non-root (uid 65532).
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/alfred-server /alfred-server
EXPOSE 8080
ENTRYPOINT ["/alfred-server"]
