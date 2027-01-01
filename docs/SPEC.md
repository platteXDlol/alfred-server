# Alfred

Draft v0.1 (2026-12-07). User stories with acceptance details: [STORIES.md](STORIES.md).

## Working rules (all Alfred repos)
- Test-driven development always: failing test first, then code.
- Ask the user before any decision (design, naming, dependency, behaviour).
- One branch per thing (`feat/…`, `fix/…`, `docs/…`, `refactor/…`, `test/…`, `chore/…`, `ci/…`); never mix two things in one branch.
- Every change goes through a PR. The agent never merges; the user merges.

## Goal
A local-first home assistant **for anyone** that can do what Alexa or Gemini can, and more:
smart home (Home Assistant MCP), web search, memory that follows up on your life, study
help (flashcards), and visible, human-like control of desktop and phone.
Simple commands feel instant (≤ 1.5 s); deep questions may take longer (≤ ~15 s, with filler).
Alfred is a character: 3D on a Pepper's ghost phone, 2D buddy or circle/wave on the desktop,
and he can jump from the phone onto the screen.

Alfred is the **layer** between people, rooms, devices and agents: voice, instant commands, timers, speaking up,
approvals, and the **characters** with their voice pipeline. Hard work goes to the agents each household plugs in (Pi, OpenCode, Claude Code, Codex, Hermes, …), which
bring their own skills, MCP servers and workflows (US-22 to US-31). Without an agent, the built-in model answers.
**Every feature must work with a local model and with a cloud model such as Claude**; small models get few,
simple tools, and the server, not the model, enforces the rules.

Success = a self-hoster installs the backend in < 30 min, adds any device they like, and
uses Alfred daily instead of Alexa/Gemini.

## Users and roles
- **Master** – owner/admin; character, butler, memory, study help, PC/phone control.
- **Household member** – voice only, non-technical; lights, timers, weather, questions.
- **Self-hoster** – installs and maintains backend and devices.
- v1: one admin account. Multiple users, voice recognition and roles (admin/member/guest/child)
  are **Could** (US-13, US-20).

## Architecture
Hub and add-ons, **separate repos**. The backend is the only required part; every device is
an optional add-on that talks to the backend only through a **documented, versioned protocol**.

| Repo | Role | Start from |
|---|---|---|
| `alfred-protocol` | **Contract**: HTTP API (OpenAPI 3.1), device protocol (`PROTOCOL.md` + JSON schemas), versioned by git tags | new |
| `alfred-server` | Brain (Go): voice turn (STT → LLM → tools → TTS), MCP tools, memory, scheduler, permissions, device registry | new, slowcore as **template** |
| `alfred-web` | **Main frontend**: web dashboard (setup wizard, settings, devices, memory, flashcards, permissions, chat with circle/wave). Svelte 5. Served by the backend, own repo. | new |
| `alfred-desktop` | **One** desktop add-on (Windows, Linux, macOS): PC control + look (circle/wave or 2D buddy, can float over all windows) | new |
| `alfred-connector` | Small Go program next to the agents (US-29): starts any ACP agent and connects it to the backend. Connects out, so that machine opens no port. Also as a Docker image | new |
| `alfred-phone` | Phone assistant app, like Gemini: circle overlay **only when spoken to**, phone control | new |
| `alfred-hologram` | Pepper's ghost phone app: **only shows the 3D character** (emotions, idle, clothes, scenes), receives the jump | `alfred/` Android app |
| `alfred-esp32` | Satellite firmware/config (mic + speaker, room) | new or ESPHome |

Backend and web are built and tested **independently against the contract**: web uses a mock
server generated from `openapi.yaml`, the server has contract tests against the same file.

Providers (STT, LLM, TTS, search, memory, smart home) are reached via **API or MCP**, so the
user decides per provider whether it runs locally or in the cloud.

## Features
**Milestones** (order proposed, see open questions):
- **M1 Brain** (`alfred-server`, `alfred-web`), split into **M1a** (US-1, 2, 3, 5, 14, 21) and
  **M1b** (US-4, 15, 17): US-1 fast commands, US-2 deep questions with
  web search, US-3 memory + follow-ups, US-4 flashcards, US-5 easy install, US-14 local first /
  privacy, US-15 timers/weather/briefing/shopping list, US-17 personality presets, US-21 modular setup.
- **M1c Agent** (`alfred-server`, `alfred-web`, `alfred-connector`; planned 2026-12-27, comes before M2), in this order:
  1. *Speaks up*: rest of US-15 (timers, alarms, reminders) and US-3 (follow-ups), basics of US-18, Telegram.
  2. *Asks first*: US-23.
  3. *Characters and agents*: US-32, US-29, US-31. The trial A1 comes before everything else, because it decides whether this works.
  4. *Tools*: US-22, US-28 (tasks).
  5. *Later*: US-8 routines, US-24, US-25, US-26, good-morning briefing. Planned in detail after 4.
- **M2 Hands** (`alfred-desktop`): US-6 visible human-like control + permission file, US-7 apps
  and media, US-8 multi-step routines, US-9 desktop presence.
- **M3 Body** (`alfred-hologram`, `alfred-desktop`): US-10 3D character (Pepper's ghost, emotions,
  idle, clothes, scenes, context), US-11 jump phone ↔ screen.
- **M4 House** (`alfred-esp32`, `alfred-phone`): US-12 ESP32 rooms, US-16 phone control,
  US-18 proactive speech with presence, US-19 updates and backups.
- **Could (later)**: US-13 voice recognition and roles, US-20 child mode.

**M1b scope (decided 2026-12-21, done 2026-12-22 with server v0.3.0 / web v0.2.0)** – tickets
P15–P17, T21–T26, W15–W17:
- **US-17 Personality**: presets Butler (today's), Friendly, Brief, plus saved own personalities
  (name + text, max 2000 characters; added 2026-12-22, P17/T26). The preset or text only replaces the character description; the rules for spoken
  answers, tools and answer language stay fixed. Name and form of address stay separate settings.
  Emotions in voice and model come with the 3D character (M3).
- **US-15 Weather**: Home Assistant first (its weather intent answers on fast path 1 when HA has a
  weather entity); otherwise the full model's `weather` tool (Open-Meteo, free, no key) for a location
  set in Settings (a place name, geocoded on save). Metric units. Without HA weather and without a
  location, Alfred says where to set one.
- **US-15 Shopping list**: Home Assistant to-do lists; adding goes through HA's list intents (fast
  paths), reading and removing items through full-model tools where HA's intents lack them. The data
  stays in HA; no own list in Alfred.
- **US-4 Flashcards**: decks with cards (front/back), edited in the dashboard or imported from CSV
  (Quizlet export: tab, comma or semicolon). Voice quiz ("Quiz me on Spanish"): due cards first, then
  new ones. **SM-2** scheduling (like Anki); the full model judges the spoken answer leniently and
  derives the rating: wrong = again, partly right = hard, right = good, "that was easy" = easy.
- **Not in M1b**: timers and alarms, the good-morning briefing (needs a calendar source), own
  shopping list, weather units setting. T20 stays postponed (see Decision Log).

## Non-goals (v1)
- No hosted Alfred service. (Cloud **providers** are allowed – the user's choice via API/MCP.)
- Languages other than **English and German**.
- No iOS apps (Android only).
- Alfred never buys or pays.
- No face recognition; presence comes from Home Assistant sensors and recent conversation.
- No access from outside the home network except via the user's own VPN.

## Data model (first sketch)
Core (M1a): person (one in v1), rooms, devices, providers, settings, sessions/turns with
timings, per-person `USER.md` / `MEMORY.md`.
M1b: saved personalities (name, text) and settings `personality` (preset + chosen saved one) and
`weatherLocation` (name, country, latitude, longitude); flashcard decks, cards with SM-2 state
(repetitions, interval, ease, due date); the running quiz per device lives in memory (deck, current card).
Later: devices (type, room, capabilities, position relative to screen for the jump),
rooms, reminders/scheduled jobs, timers, flashcard decks + cards + review stats,
routines, permission file (per device, allow-list), proactive-speech settings per room.

## Auth and permissions
- Dashboard: single account (username + password, HttpOnly session cookie; slowcore behaviour as template).
- Devices: paired with the backend, each with its own revocable token.
- Actions on PC/phone: **permission file** (allow-list per action/app, e.g. "open any file"
  or "only Word, YT Music, Discord"); risky actions (send, delete, close unsaved) ask first;
  "Alfred, stop" or user input interrupts at once.

- Alfred's own tools and his MCP servers: the server decides *allowed / ask first / off*, never the model.
- An agent's own tools follow **the agent's** permissions; its questions reach the user through Alfred, and Alfred never
  answers one by himself. An agent with web access *and* a console can be tricked by a web page: Alfred cannot
  prevent that from outside. So agents run on their own machine or container, without Alfred's keys and with only the
  folders the user shares, and the Agents page says so.
- Alfred has no console: his container holds the keys.
- What agents, MCP servers and Telegram messages from others return is **outside text**: it can never trigger an action.

## Interfaces
- Web dashboard (`alfred-web`) + HTTP API (contract in `alfred-protocol/openapi.yaml`).
- Device protocol (voice + Alfred events: state, emotion, text, commands, handover) over Wyoming (decided); browser push-to-talk over WebSocket (`alfred-protocol/PROTOCOL.md`).
- MCP client for tools (Home Assistant, search, …).
- **ACP** client (Agent Client Protocol) for agents; MCP server that offers Alfred's abilities to them.

## Deployment
Backend: small Docker image (single Go binary + web build) + compose. Add-ons: own releases
(APK, desktop installers, firmware image).

## Acceptance criteria
Per story in [STORIES.md](STORIES.md); converted to Given/When/Then per ticket.

## Risks and open questions
1. Order after M1c: PC control (M2), then wake word and room speaker (M4), then the 3D character (M3) – proposed, confirm when M1c is done.
2. Jump direction (US-11): phone position set once in the dashboard – assumed ok, confirm.
4. Desktop input emulation details.
   Risk: Linux **Wayland** restricts input emulation and always-on-top overlays; macOS needs accessibility permission.
5. `alfred-phone` control on Android: Accessibility Service + default-assistant role –
   fine for sideloaded APKs, risky for Play Store.
6. ESP32: own firmware vs. ESPHome voice config vs. existing Wyoming satellite firmware.
10. Branch protection on `main` (user sets it in GitHub).

## Decision Log
- 2026-12-07 – Multi-repo hub + add-ons – user wants a normal user to set up only the backend and add any device; everything combinable.
- 2026-12-07 – Main frontend = web dashboard (`alfred-web`) – reachable from every device without install.
- 2026-12-07 – One desktop add-on (control + look) – only one program on the PC; look is a setting.
- 2026-12-07 – Two phone apps: `alfred-hologram` (3D only) and `alfred-phone` (Gemini-like assistant with control) – different devices and purposes.
- 2026-12-07 – Providers via API/MCP, local or cloud is the user's choice – local first, not local only.
- 2026-12-07 – English only in v1 – keeps prompts, voices and tests simple.
- 2026-12-07 – Human-style typing is a setting; permissions in a file with allow-lists – user request.
- 2026-12-07 – US-13 and US-20 are Could – nice, not needed for v1.
- 2026-12-07 – Device protocol = Wyoming + Alfred events – existing code and satellites already speak Wyoming; one connection per device.
- 2026-12-07 – Fast path = intent matcher first, small fast LLM as fallback, full LLM for the rest – fast and reliable for fixed commands, flexible for free phrasing.
- 2026-12-07 – Desktop add-on = Tauri (Rust + web UI) – small, overlay and 2D model reuse web tech.
- 2026-12-07 – Backend = clean new `alfred-server`; slowcore stays untouched as reference – Alfred's core (persons, devices, rooms, scheduler, permissions) differs from slowcore's agent/dashboard model; most of slowcore would be deleted or rewritten.
- 2026-12-07 – Working rules: TDD, ask before decisions, one branch per thing, PR always, user merges – user rule.
- 2026-12-07 – Permission file lives on the executing device (desktop/phone), server cannot exceed it – a compromised server or token cannot widen rights.
- 2026-12-07 – Actions triggered after reading untrusted content (web results, messages) always need confirmation – prompt-injection protection.
- 2026-12-07 – M1 split into M1a (voice loop, HA fast path, web search, memory, setup) and M1b (scheduler, flashcards, personality presets) – M1 had 9 stories, too big.
- 2026-12-07 – `person` table from the start, exactly one person in v1 – avoids an expensive migration for US-13 later.
- 2026-12-07 – Latency: automated tests with fake providers check the server share; real end-to-end times measured on user hardware and shown in the dashboard – targets depend on hardware.
- 2026-12-07 – Devices: LAN only, pairing code from dashboard, one revocable token per device; TLS optional via reverse proxy – simple setup for anyone.
- 2026-12-07 – GitHub: user creates repos, agent clones to /opt/projects/alfred and contributes as HLC-Penumbra via PRs – user decision.
- 2026-12-07 – Planning docs move to `alfred-server/docs/` – first repo anyone sees, next to protocol docs.
- 2026-12-08 – Licence MPL-2.0 for all repos – anyone (also companies) may use and modify; changes to Alfred's files stay open, own new files may be closed; copyright notices stay. Limit: does not cover pure SaaS use.
- 2026-12-08 – Backend = Go (supersedes TypeScript) – user wants lightweight and fast in production: single small binary, ~10–20 MB RAM, small image. Consequence: slowcore is a template, not copied code.
- 2026-12-08 – Frontend = Svelte 5 – smallest bundle, fast, reusable later in the Tauri desktop UI.
- 2026-12-08 – Database = SQLite – no extra server, lowest RAM, one-file backup.
- 2026-12-08 – Contract-first in separate repo `alfred-protocol` (OpenAPI 3.1 + PROTOCOL.md + JSON schemas, git tags) – backend, web and add-ons are built and tested independently by separate agents.
- 2026-12-08 – US-1 intents via Home Assistant's built-in intents first; own matcher maybe later – less code, HA knows devices and rooms.
- 2026-12-08 – Web search via a generic search-provider interface (API), user picks SearXNG/Brave/Tavily/… – user choice.
- 2026-12-08 – Hindsight/Honcho in M1b; M1a uses built-in memory only – smaller M1a.
- 2026-12-08 – First test device = push-to-talk in the web dashboard – any user can try Alfred without extra hardware.
- 2026-12-08 – Repos: platteXDlol/alfred-server, alfred-web, alfred-protocol (public), cloned to /opt/projects/alfred/.
- 2026-12-08 – Server stack (T1): Go 1.27, standard library `net/http` router, golangci-lint v2, `make check` as the one check command, final image `distroless/static-debian12:nonroot`, config via env (`ALFRED_HTTP_ADDR`, default `:8080`) – no router dependency needed since Go 1.22; distroless is tiny, non-root, has CA certs and no shell. Consequence: builds are CGO-free (affects the SQLite driver choice in T3).
- 2026-12-09 – Images are released manually for now: `make release VERSION=x.y.z` pushes `alfred/alfred-server:x.y.z` + `latest` to the owner's Zot (`zot.homelab`, HTTPS) – GitHub-hosted runners cannot reach the LAN; a self-hosted runner on a public repo is a risk. Automatic publishing stays in T18.
- 2026-12-09 – Contract tests (T2): `api/openapi.yaml` is a byte-identical copy of an alfred-protocol tag (CI checks it), validated with kin-openapi; tests reject response fields the contract does not list, the contract itself stays tolerant – offline tests, contract updates visible as a diff, new fields stay non-breaking for clients.
- 2026-12-09 – Database (T3): `modernc.org/sqlite` (pure Go – keeps the static CGO-free distroless build), own migration runner on `PRAGMA user_version` (forward-only on startup, no dependency), data in `ALFRED_DATA_DIR` (`/data` volume in the image), IDs `prefix_` + 12 random base32 chars (readable, type visible, not guessable).
- 2026-12-09 – Auth (T4): argon2id password hashes (OWASP first choice), sessions in the DB as token hashes, 30 days sliding (stay logged in on used devices; a DB copy grants no login), wrong current password on change → 400 field error (401 would log the dashboard out), `reset-password` CLI with hidden prompt, in-memory login limit 10 failures / 15 min per client IP (behind a proxy effectively global until X-Forwarded-For is trusted).
- 2026-12-09 – Providers (T5): API keys sealed with AES-256-GCM (secret.key, row id bound as associated data so a copied ciphertext does not open in another row); base URL with or without `/v1`; LAN/localhost allowed (local models are the main use case; only the owner can add providers); test timeout 10 s, no redirects (could carry the key to another host); voices from `GET /v1/audio/voices` asked per model (audio.cpp lists voices per model; owner uses self-hosted audio.cpp, no OpenAI voice list).
- 2026-12-11 – Pairing (T6): 6-digit code valid 10 min, single use, one open code at a time (a new one replaces it), kept in memory (restart = create a new code); 10 wrong codes in a row drop the open code, so 10 guesses out of 1,000,000 is the whole chance and no 429 is needed on the public route; device token 32 random bytes, stored as SHA-256; revoke deletes the device row (pair again to reuse).
- 2026-12-13 – Custom voices: a voice library in Alfred (several uploaded reference recordings, name + reference text), sent as `voice_ref` / `reference_text` to voice-cloning TTS (audio.cpp CosyVoice3 / VoxCPM2) – owner wants a few custom voices; slowcore's single reference voice per agent was too limited. Tickets: protocol P6, server T19, web W11.
- 2026-12-13 – Settings (T10): table `settings` (one row) + `model_choice` (one row per job, `provider_id` REFERENCES provider ON DELETE RESTRICT, so the database itself keeps a model from pointing to a deleted provider); default name `Alfred`, form of address empty; nested field errors use dotted keys (`homeAssistant.url`, `models.fastModel`) as the dashboard expects; saving checks only that the provider exists and the model is not empty (no provider call, so saving works while a provider is offline); HA token and search key sealed with secretbox, bound to their field; deleting a provider in use → 409 `provider_in_use` naming the jobs.
- 2026-12-13 – Device connections (T7): Wyoming TCP on `ALFRED_WYOMING_ADDR` (default `:10700`); no idle timeout – idle devices stay connected for hours, TCP keepalive (30 s idle, 3 probes 10 s apart) drops vanished peers, so no ping/pong protocol change is needed; a new connection of the same device replaces the old one (a reconnecting device is never locked out by its own half-open socket); revoking a device closes its connection at once with `error unauthorized`; `lastSeenAt` is set on connect and disconnect; limits from slowcore: event max 1 MiB, `alfred-hello` within 5 s, max 100 connections; broken frames → `error invalid_event`, too many connections → `error too_many_connections`.
- 2026-12-14 – Voice turn (T8): the answer is spoken **sentence by sentence** while the model still writes (true text streaming into TTS is impossible: `/v1/audio/speech` takes finished text, audio.cpp even answers with a whole WAV); no conversation history yet (every turn stands alone until memory, T15); minimal system prompt with name and form of address until the butler prompt (T16); barge-in in T8 (new `audio-start` cancels the answer, `audio-stop`, `alfred-state listening`); a failing provider or a missing model → `error` (`provider_failed` / `not_configured`) + `alfred-state idle`, connection stays open; models are read from the settings per turn; timeouts STT 30 s, LLM 60 s, TTS 30 s per sentence; recording max 60 s (`recording_too_long`), microphone audio 16-bit mono 8–48 kHz (`invalid_audio`); TTS audio is passed on in the provider's rate (announced in `audio-start`, no resampling).
- 2026-12-14 – Browser transport (T9): library `github.com/coder/websocket` (small, maintained, context API; no self-written handshake); logout and password change end open voice sockets at once via the auth service (`SessionContext`), with a clean close `1000` so the dashboard does not reconnect; `Origin` must equal the `Host` header (no config; a reverse proxy must pass the original Host); browsers get a temporary `brw_…` id, are not devices (not listed, not online, no lastSeenAt) and share the 100-connection limit; a session that only expires by idle time does not close an open socket.
- 2026-12-16 – The homelab moved to `*.lab.homelab` with a new root CA: the registry is now `zot.lab.homelab` (was `zot.homelab`).
- 2026-12-16 – Home Assistant (T11, T12): MCP client `modelcontextprotocol/go-sdk` (official, Streamable HTTP to `/api/mcp`); HA time limit 3 s in a voice turn (no long silence), 10 s for the test button; fast path 1 via REST `POST /api/conversation/process` with `agent_id: conversation.home_assistant` – only HA's built-in intents, so HA never hands the text to its own LLM; `error` (e.g. `no_intent_match`) continues to fast path 2.
- 2026-12-16 – Fast path 2 (T13): no rule and no separate classifier; the fast model gets the HA tools plus a `hand_to_full_model` tool and either acts or hands over – one model call, understands free phrasing ("can you turn off the light").
- 2026-12-16 – Release (T18): one image – a build stage clones `alfred-web` at a pinned tag and builds it, the Go server serves the files (one container, one port, same origin); a GitHub Action publishes `ghcr.io/plattexdlol/alfred-server` on a version tag so anyone can do the quick install, `make release` to Zot stays for the homelab.
- 2026-12-16 – Custom voice audio (T19): ffmpeg converts uploads (all contract formats incl. M4A/WebM) to 24 kHz mono; a static ffmpeg binary (pinned `mwader/static-ffmpeg`) is copied into the distroless static nonroot image – no contract change, still no shell, about +50–80 MB. Web (W11): upload and browser recording; custom voices offered for every TTS model (no voice-cloning flag in the contract).
- 2026-12-17 – Home Assistant endpoint (T11): Alfred uses `/api/mcp/assist`, not `/api/mcp` – the smoke test showed `/api/mcp` combines all of HA's LLM APIs (70 tools, incl. admin tools that delete areas or change the core config); the Assist API has exactly the 20 voice-control tools an LLM should reach (least privilege). One MCP session per use (no reconnect logic); a saved URL containing `/api/` is rejected, because Alfred adds the path itself.
- 2026-12-17 – Fast path 1 (T12): when Home Assistant is down, slow (3 s) or not set up, the text goes on to the model instead of ending the turn – questions keep working while HA is down. With HA set up the full model is optional, so an HA-only setup works without an LLM.
- 2026-12-17 – Fast path 2 (T13): the fast model's plain-text reply (no tool call) follows the setting `fastModelAnswers` (default `false` = hand to the full model) – the right choice depends on the owner's small model. After an HA tool call, a second fast-model call without tools phrases HA's result (natural replies, also for errors; streams like any answer). HA's tool list fails → full model; a tool call fails → spoken "Home Assistant is not reachable.".
- 2026-12-17 – Web search (T14): the full model decides via a `web_search` tool (streamed answers stay streamed; works without a fast model); a filler is spoken when a search starts; results go to a second call as untrusted data **without tools**, so web content can never trigger an action (the confirmation flow comes with T20); sources on request need history and move to T15.
- 2026-12-17 – Turn timings (T17): every turn with a route is stored (also failed or cut-off ones – the slow and broken turns are the interesting ones); `firstToken` = first answer text on any route; transcripts are personal data, so at most 1000 turns and 30 days; device ID as plain text (browser IDs are temporary, history outlives a deleted device).
- 2026-12-17 – Device protocol version (bug found in T17): the device protocol (`0.1.0`) and the HTTP contract (`0.3.x`) have separate versions; `devicelink.ProtocolVersion` owns the device one, so the server can no longer refuse devices after a contract bump.
- 2026-12-17 – Personality and language (T16): built-in classic butler with dry wit (presets M1b); answer language as a setting (`null` = the user's language, or an ISO 639-1 code) that also drives HA's intent language and the fillers – the smoke test showed HA's intents only understand the configured language ("Wie spät ist es?" is not handled with `en`).
- 2026-12-21 – Memory files (T15a): USER.md / MEMORY.md in SQLite (one backup file, atomic writes), one line per entry; size as a setting `memorySize` small/medium/large (small = Hermes budgets 1375 / 2200 bytes) so owners fit it to their model – both files are in the full model's prompt every turn; lowering keeps the file and only blocks growth (no data loss); memory only for the full model; one tool round, answer without tools, so web content can never write memory. T15 split into T15a (files) and T15b (conversations).
- 2026-12-21 – Conversations (T15b): per device, ends after `sessionIdleMinutes` (setting, default 15); history for the full model within 50 % of the context (Hermes); context size auto-detected (the size the server runs with – Ollama defaults to 4096 whatever the model could do) with a per-model override; kept 90 days; `DELETE /sessions` also deletes the turns (they hold what was said). Compaction (T15c) is deterministic like pi-blackhole/pi-vcc – no second model call on a local GPU; lasting facts already go to USER.md/MEMORY.md through the memory tool (blackhole's "observational memory").
- 2026-12-21 – Compaction + session search (T15c): deterministic like pi-vcc – verbatim tail ≤ 25 % of the context, older exchanges as question + first sentence, oldest lines omitted with a count; recomputed each turn instead of a stored rolling summary (cannot drift, same result); `session_search` over all devices (one person in v1) via SQLite FTS5 kept in step by triggers.
- 2026-12-21 – Release image + quick install (T18): one container serves API and dashboard on one port/origin (`ALFRED_WEB_DIR`, SPA fallback, nginx cache rules); the web is built in the server Dockerfile from a pinned alfred-web tag fetched with BuildKit `ADD <git>#tag` (no git in the image); a version tag publishes `ghcr.io/plattexdlol/alfred-server` (public, `GITHUB_TOKEN`), `make release` to Zot stays; `compose.image.yml` brings Speaches for local speech (port only on 127.0.0.1 for model downloads); the quick install points to localhost, an SSH tunnel or HTTPS because browsers allow the microphone only there.
- 2026-12-21 – M1b scope (owner interview): weather (HA first, Open-Meteo fallback with a location in Settings), shopping list via HA to-do (gaps filled with full-model tools, no own list), flashcards with a dashboard editor + CSV import, SM-2 scheduling with the rating derived from the model's lenient judgment (voice cannot ask for a four-step rating every card), personality = 3 presets + custom text that only replaces the character part. Timers/alarms and the morning briefing moved to a later milestone. T20 stays postponed: the full model still gets no tools after reading web results, so the new list tools cannot be triggered by web content. Resolves open questions 8 (decks) and 9 (presets).
- 2026-12-22 – Shopping list (T23): the full model gets one fixed `todo_list` tool (read, add, complete, remove) that uses HA's own to-do tools; HA's tools are not listed to the full model, because that would cost every question an HA connection (up to 3 s when HA is down). Tool names are matched by their ending (HA 2026.12 renamed `todo_get_items` to `todo__get_items`) and list names come from HA's tool schema (reading needs the exact spelling). An unknown list changes nothing; Alfred asks which one.
- 2026-12-22 – Flashcards (P16, T24): own small system, not an external MCP – Anki MCPs need Anki Desktop over stdio, Flash/Engram are an extra app with OAuth; Alfred keeps the quiz state (current card) on the server, which a voice quiz needs because history stores only what was said, and small models do not have to chain tool calls. CSV import only (Quizlet and Anki text exports; tab if the first card line has one, else semicolon, else comma; Anki's `#separator:` header is read; all or nothing with the line number); no `.apkg`. Deck names unique ignoring case so "Quiz me on <deck>" finds one deck; due dates are the server's local date (`TZ`, UTC by default).
- 2026-12-22 – Flashcard quiz (T25): the running quiz lives in memory per device and ends after `sessionIdleMinutes` of silence (every grade is saved to the card at once, so a restart only loses the running round); while it runs, the current card with its right answer is in the full model's system prompt (history keeps only what was said) and the fast paths are skipped (the full model judges every answer; "light" must not reach HA). `quiz_grade`/`quiz_stop` are offered only during a quiz, `quiz_start` always. SM-2 updates the ease first, then the interval; a wrong card comes back at the end of the quiz, at most 3 asks per card, at most 20 cards per quiz.
- 2026-12-23 – First clause (T30): only the first piece of an answer may end at a comma, semicolon or colon (at least 25 characters, at least 10 more following), because many TTS servers send nothing until the whole piece is rendered; measured with voxcpm2: 0.7–1.1 s instead of 2.0–2.4 s to the first audio. Later sentences stay whole so they sound natural.
- 2026-12-23 – Thinking switch (P18, T31): the full model answers without thinking by default (`models.fullModelThinking`), because thinking delays the first word (0.3–0.4 s vs. 1.4–2.4 s with the owner's model; right tool in 18 of 18 cases both ways). Sent as `chat_template_kwargs.enable_thinking=false` (llama.cpp, vLLM, SGLang); a server that answers 400/422 is asked again without it.
- 2026-12-23 – Next steps (owner): speed → MCP servers with a Tools page (own tools such as flashcards can be switched off, not removed; T20 first) → routines, before the rest of M2. A routine is a trigger phrase with fixed steps and never reaches a language model.
- 2026-12-23 – Tool use in the history (T32): each exchange stores the tools it used (name, arguments, result clipped to 500 characters) and the full model sees them as real tool calls. Without them it learned to claim "done" without calling a tool once thinking was off (owner's model, 5 conversations: list follow-ups 4 of 15 → 15 of 15, quiz answers graded 3 of 15 → 15 of 15). Results of web and session search are never kept, so untrusted text still cannot reach a request with tools (T14); fast-path actions appear as one `home_assistant` call. An extra prompt rule and notes in the answer text were tried and did not help.
- 2026-12-23 – Questions skip the fast model (T36, owner): after Home Assistant's own commands a question goes straight to the full model, because the small model picked an acting tool for "What is on at the cinema?" (resume playback). The first word decides (English and German), not the question mark: "Can you turn off the light?" is a command. The full model reads devices with the read-only tool `home_state` (HA's GetLiveContext); its result stays out of the history like web results. The setting "Fast model may answer small talk itself" therefore no longer covers questions such as "How are you?". Without a full model, questions still go to the fast model.
- 2026-12-23 – Full model acts at home (T37, owner): it gets the tool `home_assistant`, which sends one complete sentence to HA's built-in commands and so reaches everything shared with Assist, but nothing else. It is not offered during a quiz. The fast paths appear in the history under the same tool name, so the model sees a tool it really has. The fast model only gets the first sentence of a conversation, because it does not know what was said before. Web page titles no longer enter the history (host names only), so a page cannot reach a request that can act at home; T20 (confirmation) stays open for answers that repeat web content.
- 2026-12-23 – Thinking per step (T38, replaces T31's meaning of "off"): the full model may think in the first step (choose tools or answer); `fullModelThinking` only decides whether it also thinks while wording the answer from tool results. Owner's models, 10 mixed conversations with HA, fast and full model: 100 of 100 steps right.
- 2026-12-23 – Several tool steps per turn (T44, owner; replaces the single tool round of T14): the full model may call tools up to 5 times in a row, e.g. read a list, then change it. T14's rule stays: once a step brought in text from outside (web search, old conversations, `home_state`, a Home Assistant answer), the model only gets one more request, without tools. A quiz step also ends the turn, because the user has to answer. The same change never runs twice in a turn. Only the first step thinks (T38). MCP tools will use the same loop; their results count as outside text unless decided otherwise.
- 2026-12-23 – Lists (T42, T44): one item goes through Home Assistant's own command (fast); several items and everything it does not understand go to the full model, never to the fast model, which removed the wrong item ("everything except the milk").
- 2026-12-27 – Milestone M1c Agent before M2 (owner; replaces the order of 2026-12-23): speaking up → asking first → agents → MCP tools → workflows. Speaking up comes first because timers and agent reports both need it.
- 2026-12-27 – Coding agents (US-29, owner): Alfred manages, he does not code. **Pi first** (rules, skills, permissions and Claude login already exist on the owner's agent machine); OpenCode possible later. Not over MCP: a job runs for an hour and asks questions in between, MCP tools are short calls. Pi's RPC mode works over stdin/stdout, hence a small `alfred-runner` next to it. Always asks before the next ticket, because the owner merges in between.
- 2026-12-27 – No console inside Alfred: his container holds the provider keys, and speech is misheard. Console work goes to the agent machine.
- 2026-12-27 – Telegram (owner) reaches the owner when no dashboard is open. Optional and off by default, because messages pass through Telegram's servers; long polling, so Alfred needs no public address.
- 2026-12-27 – Languages: English and German (replaces "English only").
- 2026-12-27 – Approvals (owner): reading and adding are free; deleting, sending and changing ask first.
- 2026-12-27 – **Pluggable agents (owner; replaces "Pi first" and the own runner protocol of the same day)**: Alfred is only the layer; each user adds the agents he already has. One standard instead of one integration per agent: **ACP**, which Pi, OpenCode, Claude Code, Codex, Hermes and many others speak, directly or through an adapter. It covers streaming text, stopping, permission questions, a system prompt and handing over MCP servers.
- 2026-12-27 – `alfred-connector`: ACP only defines stdin/stdout so far (a network transport is being specified), and Alfred's container has no shell, so a small program starts the agent and connects it.
- 2026-12-27 – The built-in model stays as the default, so Alfred works without an agent, but gets no console, skills or plugins.
- 2026-12-27 – Pi over ACP: the adapter in the official list (`svkozak/pi-acp`) ignores MCP servers from the client, `wenzewoo/pi-acp` passes them on. Chosen in the trial A1.
- 2026-12-27 – Measured: Pi with a short prompt and one tool gives the first word after 1.1 and 1.5 s (median of 5, two runs, `hlc-coding-5.5`), like today's full model; with the owner's complete coding setup 4.5 s. An agent behind a character needs a lean profile.
- 2026-12-27 – Characters (US-32, owner): name + prompt + voice + brain, per room or device, switched by voice. This is the pipeline; there is no second thing with that name. They grow out of the saved personalities (T26) and replace one main agent for everything. Speech to text, the fast paths, permissions and connections stay global.
- 2026-12-27 – Characters, proposed with the plan: all share one memory about the user; a switch starts a new conversation and lasts until the next switch; a character never has more rights than the others.
- 2026-12-27 – **Trial A1, result: ACP works.** One throwaway client drove Pi 1.12.0 (two adapters) and OpenCode 1.19.6 in a container that reached only the model server and a simulated home. Text only, not yet built into Alfred. Scripted conversations (11 steps) with `hlc-coding-5.5`:

  | | right | first word, new conversation | with tools | small talk |
  |---|---|---|---|---|
  | Alfred today, two runs | 88/88, 54/55 | 3.6 / 3.8 s | 3.5 / 4.3 s | 1.8 / 2.0 s |
  | Pi, thinking | 55/55 | 3.8 s | 3.4 s | 2.4 s |
  | Pi, no thinking | 83/88 and 80/88 | 2.7 / 1.4 s | 2.5 / 1.3 s | 2.1 / 0.4 s |
  | OpenCode, thinking | 33/33 | 8.1 s | 2.3 s | 0.9 s |

  Stopping took 0.02 s or less, refused shell commands did not run, allowed ones did. The times vary because other models were loaded on the same server.
- 2026-12-27 – What A1 means for the tickets: (1) `wenzewoo/pi-acp` hides the client's MCP tools behind a tool search; the agent then claimed it cannot check the weather. With the tools visible (one changed word, tested as a patch) it worked. `svkozak/pi-acp` ignores tools and system prompt from the client; both can be set in Pi's own files. (2) OpenCode takes no system prompt over ACP; it needs an agent in its own config. (3) Alfred has to tell the agent what the quick paths did in between, otherwise "And butter?" makes no sense. (4) OpenCode says nothing after a refused permission, so Alfred must. (5) The Pi adapter adds a line of statistics to each answer, which must not be spoken. (6) OpenCode's first answer is slow; try to prepare the session in advance.
- 2027-01-01 – Custom voices (owner): any length may be uploaded (from 5 s, up to 100 MB), only the first 14 s are used. VoxCPM2 in audio.cpp refuses recordings from just under 15 s on. When a recording is cut, Alfred transcribes the 14 s itself, because the reference text must match exactly what is sent. Voices stored before are cut when speaking, without text.
