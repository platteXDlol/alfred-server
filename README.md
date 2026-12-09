# alfred-server

The backend of **Alfred** – a local-first home assistant for anyone: smart home via
Home Assistant, web search, memory that follows up on your life, study help, and (later)
visible control of your desktop and phone. Devices (browser, desktop, phone, Pepper's ghost
hologram, ESP32 satellites) are optional add-ons that connect to this server.

Status: **M1a in progress** – skeleton only (`GET /api/v1/health`). See [docs/SPEC.md](docs/SPEC.md) and [docs/TICKETS.md](docs/TICKETS.md).

## Run

```sh
docker compose up --build        # http://localhost:8080/api/v1/health
```

Development: Go 1.27 and golangci-lint v2, then `make check`.

## Related repos
- [alfred-protocol](https://github.com/platteXDlol/alfred-protocol) – the contract (HTTP API + device protocol)
- [alfred-web](https://github.com/platteXDlol/alfred-web) – the dashboard

## Licence
[MPL-2.0](LICENSE)
