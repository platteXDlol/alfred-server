# AGENTS.md – alfred-server

The backend ("brain") of **Alfred**, a local-first home assistant for anyone.
Read first: [docs/SPEC.md](docs/SPEC.md) (goal, architecture, decisions),
[docs/STORIES.md](docs/STORIES.md) (personas, user stories), [docs/TICKETS.md](docs/TICKETS.md) (work items).

## Repos
| Repo | Role |
|---|---|
| [alfred-protocol](https://github.com/platteXDlol/alfred-protocol) | **Contract**: `openapi.yaml` (HTTP API), `PROTOCOL.md` (devices). This server implements it. |
| `alfred-server` (this) | Backend in Go |
| [alfred-web](https://github.com/platteXDlol/alfred-web) | Dashboard in Svelte 5, served by this server |

## Stack (decided)
- **Go**, single binary, small Docker image – chosen for low RAM and fast production behaviour.
- **SQLite** for all data (one file, easy backup).
- Providers (STT, LLM, TTS, search, Home Assistant) are reached via API or MCP; local or cloud is the user's choice.
- Go 1.27, standard library `net/http` router, golangci-lint v2, final image `distroless/static-debian12:nonroot` (T1) plus a static ffmpeg (pinned `mwader/static-ffmpeg`, T19). Further libraries are decided in the tickets that need them (ask first).

## Working rules (all Alfred repos – mandatory)

1. **Test-driven development.** Write or change a test first, run it, see it fail, then write the code. A bug fix starts with a test that reproduces the bug.
2. **Ask before any decision.** Design, naming, dependencies, behaviour, tools: offer 2–3 options with a recommendation and wait for the owner's answer. Do not invent requirements. Record decisions in the PR description (and in `alfred-server/docs/SPEC.md` → Decision Log when they are project-wide).
3. **One branch per thing.** Branch names: `feat/…`, `fix/…`, `docs/…`, `refactor/…`, `test/…`, `chore/…`, `ci/…`. Never put two unrelated things in one branch. Branch from an up-to-date `main`.
4. **Every change goes through a pull request. Never merge yourself** – the owner reviews and merges. Never commit or push to `main`. Never force-push. Never rewrite pushed history.
5. **Commits:** `type(scope): short summary` in English; small, one logical step each. Before committing run `git status` and `git diff --staged`; no secrets, no unrelated files.
6. **Verify before saying done:** run the full test suite, linter and type/contract checks yourself and read the output. The PR description says what changed, which tests prove it, and what was not checked.
7. **Secrets** never go into tracked files. Use `.env` (gitignored) and `.env.example` with placeholders.
8. Code, identifiers, comments, commit messages and PR text are in English.

## Rules specific to this repo

- **The contract leads.** Implement exactly what `alfred-protocol` says. If the contract is wrong or missing something, stop and propose a PR to `alfred-protocol` first – never invent endpoints or fields here.
- Every HTTP response in tests is validated against the pinned contract: start handlers with
  `contracttest.NewServer(t, handler)`. It fails the test on an endpoint or status not in the contract,
  a schema mismatch, or any field the contract does not list. Only tests of requests outside the
  contract (unknown path or method) and server lifecycle tests use plain `httptest`.
- The contract is pinned in `api/openapi.yaml` (never edit by hand). Update: `make contract VERSION=x.y.z`,
  then set `httpapi.ProtocolVersion` to the same version (a test enforces it).
- Database: SQLite via `internal/db` (`modernc.org/sqlite`, no CGO). Schema changes are new files
  `internal/db/migrations/NNNN_name.sql` (next number, no gaps); they run on startup. **Never edit a
  merged migration** – databases in the field already ran it. Public IDs come from `id.New("prefix")`.
- Auth (`internal/auth`): one owner account, argon2id hashes, sessions stored as SHA-256 token hashes
  (30 days, sliding). New routes in `httpapi.NewHandler` use `private(...)` (session required, contract
  default); only routes with `security: []` in the contract use `public(...)`.
- Tokens (sessions, devices) are stored only as SHA-256 hashes; the plain token is returned once.
- Secrets in the DB (provider API keys, later HA token etc.) are sealed with `internal/secretbox`
  (AES-256-GCM, key from `secret.key`, row id as associated data) and never returned by the API.
- Keep packages small and focused; no "god files". A voice turn is composed of small stages.
- Provider calls are always behind interfaces so tests use fakes; tests never need a GPU, network or real API keys.
- Voice replies must never hang on a failing provider: every external call has a timeout.
- Reference implementation: `/opt/projects/alfred/whoming-slowcore` (TypeScript, owner's private repo). Use it as a template for behaviour and test cases; it stays untouched.

## Commands

Needs Go 1.27, golangci-lint v2.15.0 and ffmpeg (the audio tests convert real recordings).

```sh
make check   # vet + lint + test + build – run before every commit; CI runs the same
make test    # go test -race ./...
make lint    # golangci-lint run (config: .golangci.yml)
make build   # static binary in bin/alfred-server (VERSION=x.y.z sets the version)
make contract-check   # api/openapi.yaml equals its alfred-protocol tag (needs network; CI runs it)
docker build -t alfred-server .          # image (distroless, non-root)
```

Release (manual, from a machine in the LAN, owner only): tag `vX.Y.Z` on `main`, then
`make release VERSION=X.Y.Z` builds the image and pushes `X.Y.Z` and `latest` to
`zot.lab.homelab/alfred/alfred-server` (Zot). Needs `docker login zot.lab.homelab` first.

Configuration (env):
- `ALFRED_HTTP_ADDR` – HTTP listen address, default `:8080`.
- `ALFRED_WYOMING_ADDR` – device listen address (Wyoming TCP, PROTOCOL.md), default `:10700`.
- `ALFRED_DATA_DIR` – data directory, default `data`; `/data` in the image. Holds `alfred.db` and
  `secret.key` (encrypts stored secrets, created once). Back up both together: without the key,
  stored secrets cannot be read.
- `ALFRED_WEB_DIR` – alfred-web build to serve next to `/api` (single-page app); empty = API only
  (development with `pnpm dev`); `/web` in the image.

Forgotten password: `docker exec -it <container> /alfred-server reset-password` (asks twice, ends all sessions).
