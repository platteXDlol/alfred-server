# alfred-server

The backend of **Alfred** – a local-first home assistant for anyone: smart home via
Home Assistant, web search, memory that follows up on your life, study help, and (later)
visible control of your desktop and phone. Devices (browser, desktop, phone, Pepper's ghost
hologram, ESP32 satellites) are optional add-ons that connect to this server.

Status: **M1a in progress** – health, first-time setup, owner login, AI providers, rooms and device pairing, settings, device connections (Wyoming TCP on port 10700, the dashboard over the WebSocket `/api/v1/voice`) and voice turns (speech → answer → speech, using the models chosen in Settings). See [docs/SPEC.md](docs/SPEC.md) and [docs/TICKETS.md](docs/TICKETS.md).

## Run

**Quick install** with the published image, the dashboard and local speech: [docs/QUICK-INSTALL.md](docs/QUICK-INSTALL.md).

From source:

```sh
docker compose up --build        # dashboard on http://localhost:8080, devices connect to port 10700
```

The image contains the dashboard ([alfred-web](https://github.com/platteXDlol/alfred-web) at the tag in
`ARG WEB_VERSION` of the Dockerfile), served next to `/api`.

Data (SQLite database and `secret.key`) lives in the `alfred-data` volume at `/data`; back up that volume.
Behind a reverse proxy (Traefik, Caddy): pass the original `Host` header through (their default) and allow
WebSocket upgrades; the voice WebSocket only accepts an `Origin` equal to that host.

Forgot the password? `docker compose exec alfred-server /alfred-server reset-password`.

Development: Go 1.27, golangci-lint v2 and ffmpeg (custom voices), then `make check`.

## Release

A version tag publishes the image to **ghcr.io/plattexdlol/alfred-server** (`0.2.0` and `latest`) through
`.github/workflows/release.yml`. After the first release, set the package to public once on GitHub
(Packages → alfred-server → Package settings → Change visibility), so the quick install needs no login.

```sh
git checkout main && git pull
git tag -a v0.2.0 -m "alfred-server v0.2.0" && git push origin v0.2.0
```

### Homelab registry (manual)

Images also go to the owner's Zot registry in the LAN (`zot.lab.homelab`, HTTPS with the homelab CA).
One-time setup on the release machine: put the homelab root CA at
`/etc/docker/certs.d/zot.lab.homelab/ca.crt` (no Docker restart needed; the root CA is `ansible/files/pki/homelab-root-ca.crt` in Homelab-Corporation), then `docker login zot.lab.homelab`.

```sh
git checkout main && git pull
make release VERSION=0.2.0   # after tagging: pushes alfred/alfred-server:0.2.0 and :latest
```

## Related repos
- [alfred-protocol](https://github.com/platteXDlol/alfred-protocol) – the contract (HTTP API + device protocol)
- [alfred-web](https://github.com/platteXDlol/alfred-web) – the dashboard

## Licence
[MPL-2.0](LICENSE)
