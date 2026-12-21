# alfred-server

The backend of **Alfred** – a local-first home assistant for anyone: smart home via
Home Assistant, web search, memory that follows up on your life, study help, and (later)
visible control of your desktop and phone. Devices (browser, desktop, phone, Pepper's ghost
hologram, ESP32 satellites) are optional add-ons that connect to this server.

Status: **M1a in progress** – health, first-time setup, owner login, AI providers, rooms and device pairing, settings, device connections (Wyoming TCP on port 10700, the dashboard over the WebSocket `/api/v1/voice`) and voice turns (speech → answer → speech, using the models chosen in Settings). See [docs/SPEC.md](docs/SPEC.md) and [docs/TICKETS.md](docs/TICKETS.md).

## Run

```sh
docker compose up --build        # http://localhost:8080/api/v1/health, devices connect to port 10700
```

Data (SQLite database and `secret.key`) lives in the `alfred-data` volume at `/data`; back up that volume.
Behind a reverse proxy (Traefik, Caddy): pass the original `Host` header through (their default) and allow
WebSocket upgrades; the voice WebSocket only accepts an `Origin` equal to that host.

Forgot the password? `docker compose exec alfred-server /alfred-server reset-password`.

Development: Go 1.27, golangci-lint v2 and ffmpeg (custom voices), then `make check`.

## Release (manual)

Images go to the owner's Zot registry in the LAN (`zot.lab.homelab`, HTTPS with the homelab CA).
One-time setup on the release machine: put the homelab root CA at
`/etc/docker/certs.d/zot.lab.homelab/ca.crt` (no Docker restart needed; the root CA is `ansible/files/pki/homelab-root-ca.crt` in Homelab-Corporation), then `docker login zot.lab.homelab`.

```sh
git checkout main && git pull
git tag -a v0.1.0 -m "alfred-server v0.1.0" && git push origin v0.1.0
make release VERSION=0.1.0   # pushes alfred/alfred-server:0.1.0 and :latest
```

## Related repos
- [alfred-protocol](https://github.com/platteXDlol/alfred-protocol) – the contract (HTTP API + device protocol)
- [alfred-web](https://github.com/platteXDlol/alfred-web) – the dashboard

## Licence
[MPL-2.0](LICENSE)
