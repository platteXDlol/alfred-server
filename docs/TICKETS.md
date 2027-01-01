# alfred-server – tickets M1a

One ticket = one branch = one PR, test first, the owner merges. Each ticket ≈ half a day.
**Q** = open decision: ask the owner before implementing.
Contract: [alfred-protocol](https://github.com/platteXDlol/alfred-protocol) (`openapi.yaml`, `PROTOCOL.md`).
Reference implementation (TypeScript, private, on the owner's machine):
`/opt/projects/alfred/whoming-slowcore` – use it as a **template for behaviour and tests**, do not copy code blindly.

**T1 Project skeleton** – `chore/skeleton`
Go module, `cmd/alfred-server`, `GET /api/v1/health` (returns version + protocol version),
test setup, lint, multi-stage Dockerfile (small final image), `compose.yml`, GitHub Actions CI.
Q: Go version; router (recommended: standard library `net/http`); linter (recommended: golangci-lint);
base image (distroless vs. alpine vs. scratch).
Decided: Go 1.27, `net/http`, golangci-lint v2.15.0, distroless static nonroot, `make check`,
`ALFRED_HTTP_ADDR` (default `:8080`).
- Given a fresh clone, when I run the check command, then build, vet, lint and tests pass.
- Given the image, when it starts, then `/api/v1/health` returns 200.
Deps: none.

**T2 Contract tests** – `test/contract`
Pin `alfred-protocol` at a version; a test helper validates every HTTP response in tests
against `openapi.yaml`. Q: how to pin (git submodule vs. copied file + version check) and which validator library.
Decided: copied `api/openapi.yaml` + `make contract`/`contract-check`, kin-openapi, unknown fields fail
in tests only (contract stays tolerant).
- Given a handler returning a field not in the contract, then the test fails.
Deps: T1, protocol P1.

**T3 Database foundation** – `feat/db-foundation`
SQLite + embedded SQL migrations. Tables `person` (exactly one in v1), `room`, `device`.
Q: SQLite driver (pure Go `modernc.org/sqlite` – no CGO, simpler builds – vs. `mattn/go-sqlite3`);
migration tool (own small runner vs. goose).
Decided: `modernc.org/sqlite`, own runner on `PRAGMA user_version`, `ALFRED_DATA_DIR` (image `/data`),
IDs `prefix_` + 12 random base32 chars.
- Given an empty data dir, when the server starts, then migrations run once and one person exists.
Deps: T1.

**T4 Setup and login** – `feat/auth`
`/setup`, `/auth/*` per contract: owner account, password hashing, HttpOnly session cookie,
password change ends other sessions, login rate limit, reset command (`alfred-server reset-password`),
encryption key generated once in the data dir. Template: slowcore `src/auth/`, `test/auth.test.ts`.
Decided: argon2id (64 MiB, t=1, p=4), DB sessions 30 days sliding, wrong current password → 400 field error,
reset CLI with hidden prompt (`x/term`); login limit 10 failures / 15 min per IP.
- Given setup is done, then `POST /setup` returns 409 and wrong credentials return 401.
Deps: T2, T3.

**T5 Providers** – `feat/providers`
`/providers*` per contract: OpenAI-/Anthropic-compatible, keys encrypted at rest, test + model/voice discovery.
Template: slowcore `src/providers/`.
Decided: base URL with or without `/v1`, LAN/localhost allowed, test timeout 10 s, voices via
`GET /v1/audio/voices` (+ `?model=` per model, audio.cpp style), no fixed OpenAI voice list.
- Given URL + key, when I test, then models are listed; no response ever contains the key.
Deps: T4.

**T6 Rooms and devices + pairing** – `feat/devices`
`/rooms*`, `/devices*` per contract; pairing code (short-lived, single use) → device token (stored hashed); revoke.
Decided: 6-digit code, 10 min, one open code at a time (in memory), 10 wrong codes drop it; revoke deletes the device.
- Given a used or expired code, then pairing returns 401.
Deps: T4.

**T7 Wyoming transport + hello** – `feat/wyoming-transport`
Wyoming framing (header, data, payload; size limits), TCP listener, `alfred-hello` / `alfred-welcome`,
version check, revoked-token refusal. Template: slowcore `src/protocol/`, `src/transport/wyoming/`.
Decided: `ALFRED_WYOMING_ADDR` (`:10700`), TCP keepalive instead of an idle timeout, new connection replaces
the old one, revoke closes the live connection, limits 1 MiB / hello 5 s / 100 connections,
`online` in `GET /devices` from the live connections.
- Given a malformed or oversized frame, then the connection closes with `error` and the server keeps running.
Deps: T6, protocol P2.

**T8 Voice turn v1** – `feat/voice-turn`
audio → STT → full LLM (streaming) → TTS (streaming) back to the device, plus `alfred-state` / `alfred-text`.
Small packages, no god file. Tested end-to-end with fake providers.
Decided: sentence-by-sentence TTS, no history, barge-in included, provider errors → `error` + idle,
models read from the settings per turn; packages `audio`, `speech`, `llm`, `turn`, `configured`.
- Given fake providers, when a device sends a turn, then it receives TTS audio and state events in order.
Deps: T5, T7.

**T9 Browser transport** – `feat/browser-transport`
Wyoming over WebSocket for dashboard push-to-talk, per protocol P3.
Decided: `coder/websocket`; logout/password change close the socket at once (auth `SessionContext`, close 1000);
`Origin` must equal `Host`; temporary `brw_…` id, shared connection limit.
Deps: T8, protocol P3.

**T10 Settings** – `feat/settings`
`/settings` per contract (assistant name, form of address, model choices, Home Assistant, search; secrets write-only).
Decided: tables `settings` + `model_choice` (FK to provider, ON DELETE RESTRICT); default form of address empty;
dotted field error keys; provider must exist and model must not be empty (no provider call);
`DELETE /providers/{id}` answers 409 `provider_in_use` while a job uses it.
Deps: T5.

**T11 Home Assistant connection** – `feat/home-assistant`
MCP client to the Home Assistant MCP server + `/settings/home-assistant/test`.
Q: Go MCP library (official `modelcontextprotocol/go-sdk` recommended).
Decided: `modelcontextprotocol/go-sdk` (Streamable HTTP to HA's `/api/mcp`, long-lived token); HA time limit
3 s inside a voice turn, 10 s for the dashboard test button (like the provider test).
Decided after the smoke test (2026-12-17): endpoint `/api/mcp/assist` instead of `/api/mcp` (only the 20 Assist
tools; `/api/mcp` also exposes HA's 51 admin tools such as `config__delete_area`); new MCP session per use; the
test button reads the version via REST `GET /api/config` (HA's MCP handshake has an empty version); a saved HA URL
containing `/api/` is rejected with a field error.
- Given HA is down, when Alfred needs it, then he says so within the time limit instead of hanging.
Deps: T10.

**T12 Fast path 1: Home Assistant intents** – `feat/fast-path-ha-intents`
Transcript goes first to Home Assistant's own intent handling; if HA handles it, answer briefly and stop.
Q: HA conversation API via REST vs. via MCP.
Decided: REST `POST /api/conversation/process` with `agent_id: conversation.home_assistant` (built-in intents
only, HA never forwards to its own LLM); `action_done` / `query_answer` → speak HA's reply, `error`
(e.g. `no_intent_match`) → continue with fast path 2.
Decided (2026-12-17): HA down, slow (3 s) or not set up → the text goes on to the model (logged, not spoken; the
spoken "not reachable" comes with T13, when a command needs an HA tool); the step lives in `configured.Models.Answer`
(`turn.Run` unchanged); with HA set up the full model is optional ("No full model set" only when HA did not handle it).
- Given fakes, then intent + HA call + reply start < 300 ms server time; unhandled text continues.
Deps: T8, T11.

**T13 Fast path 2: small model** – `feat/fast-path-model`
Unhandled short commands go to the configured fast model with HA tools; questions go to the full model.
Q: how to decide "command vs. question" (rule vs. fast model classifies).
Decided: no separate classifier – the fast model gets the HA tools plus a `hand_to_full_model` tool;
it acts itself or hands the text to the full model (one model call).
Decided (2026-12-17): after a tool call a second fast-model call (no tools, streamed) says one sentence about
HA's result; tool calls for OpenAI and Anthropic; HA's tool list fails → full model (logged), a tool call fails →
spoken "Home Assistant is not reachable."; a plain-text reply follows the setting `models.fastModelAnswers`
(contract v0.3.0, default `false` = hand to the full model); fast model not set or failing → full model.
- Given fakes, "turn off the lamp" → HA gets the tool call, Alfred speaks the fast model's sentence, no full model.
- Given `hand_to_full_model`, a failing tool list, a failing fast model or no fast model → the full model answers.
- Given a failing tool call → "Home Assistant is not reachable."
Deps: T12, P8.

**T14 Web search + filler** – `feat/web-search`
Search-provider interface (SearXNG, Brave, Tavily; user picks) + `/settings/search/test`;
immediate filler phrase when the full/search path is taken; search results marked untrusted
(actions after reading them need confirmation).
Decided (2026-12-17): the full model gets a `web_search(query)` tool (only when search is set up) and keeps
streaming; on a call → filler (only if the model said nothing yet; fixed English phrases until T16) → search
(5 results, snippets only, 5 s; test button 10 s) → second streamed call with the results marked untrusted and
**no tools**; a failed search is told to the model, which still answers; a model that rejects tools (HTTP 400/422)
answers without search. "Sources on request" moves to T15 (needs conversation history); the confirmation step
moves to T20.
- Given a search question, then a filler is sent within 1 s (fakes), even while the search still runs.
Deps: T8, T10.

**T15 Memory** – split into T15a and T15b (decided 2026-12-21: one PR each, reviewable).
Template: slowcore `src/memory/files.ts`, `sessions.ts`.

**T15a Memory files** – `feat/memory`
`USER.md` / `MEMORY.md` of the (single, v1) person in SQLite, `GET`/`PUT /memory/{file}`, `memory` tool
(add/replace/remove) for the full model, both files in its system prompt every turn.
Decided (2026-12-21): size is the setting `memorySize` (contract v0.5.0, P13): small (default; USER.md 1375,
MEMORY.md 2200 bytes), medium ×2, large ×4; lowering deletes nothing – a larger file stays and only shrinks.
One line = one entry (`- …`); replace/remove need text that matches exactly one line. Full model only (the fast
model stays small). One tool round: memory and web_search run, then the answer call has no tools – memory is
written before any web page is read.
- Given a full file, when the tool adds an entry that does not fit, then it errors and nothing is lost.
Deps: T8, P13.

**T15b Conversations** – `feat/sessions`
History within a session (follow-up questions), `DELETE /sessions`, `/memory/export`.
Moved from T14: sources are named on request ("what were your sources?" in a later turn).
Decided (2026-12-21): a conversation per device ends after `sessionIdleMinutes` (contract v0.6.0, P14; default 15)
of silence; every answered exchange (all paths, with sources) is stored, kept 90 days. The full model gets the
current conversation; system prompt + memory + history stay within 50 % of its context (Hermes' threshold), the
oldest exchanges drop first (T15c compacts instead). Context size: `contextTokens` override, else detected
(vLLM/OpenRouter `/v1/models`, llama.cpp `/props`, LM Studio, Ollama `num_ctx` / running size / 4096 – the size
the server runs with, not the model maximum), else 8192. `DELETE /sessions` also deletes the turns. Export zip:
`USER.md`, `MEMORY.md`, `conversations.json`.
Deps: T15a, P14.

**T15c Compaction + session search** – `feat/compaction`
Blackhole-style deterministic compaction (no model call): recent tail verbatim, the user's last questions,
a brief transcript of older exchanges, rolling forward; session search tool over past conversations (FTS5).
Decided (2026-12-21): the newest exchanges stay verbatim within 25 % of the context (the last one within 50 %);
older ones become `You: <question ≤ 300 chars>` / `Alfred: <first sentence>` (source names) in the system prompt;
if those do not fit either, the oldest lines go with "…(N earlier exchanges omitted)". Recomputed from the stored
exchanges every turn (no stored summary). `session_search` (full model) searches all devices' conversations,
current one included (its omitted part must be findable), 5 hits by BM25, each word quoted.
Deps: T15b.

**T16 Default personality** – `feat/personality-default`
Built-in butler system prompt using assistant name and form of address. (Presets = M1b.)
Decided (2026-12-17): classic English butler – calm, loyal, discreet, slightly formal, occasional dry wit, never
servile or sarcastic; short spoken answers. Language: setting `language` (contract v0.4.0, P12) – `null` = answer
in the user's language (default), a code = always that language; a set language also drives Home Assistant's
intent language (else `en`) and the filler phrases (built in: en, de; others → English). Emotions and owner-edited
personality are not part of T16 (emotions: own ticket; presets/editing: M1b).
- Given `language: de`, then HA gets German intents and the filler is German.
Deps: T8, T10, P12.

**T17 Turn timings** – `feat/turn-timings`
Store per-turn path and timings; `GET /turns` per contract.
Decided (2026-12-17): a turn is stored once a route started answering – also if it then fails or is cut off
(barge-in); turns without a route (speech to text failed, nothing said, no model) are not stored. Times count from
the end of speech; `firstToken` = first answer text sent to the device on every route (also HA's reply and the
filler). Retention: at most 1000 turns and none older than 30 days (pruned on insert). An invalid `limit` → 400
(contract v0.3.1, P10).
- Given fakes with known delays, the stored times match them (speech to text, first text, first audio, total).
- Given a barge-in, the cut-off turn is stored with its times so far.
Deps: T8.

**T18 Release image + quick install** – `docs/quick-install`
CI publishes the image (with the `alfred-web` build inside); `compose.image.yml`; quick-install
guide (< 30 min to first answer). Q: how the web build gets into the image (release artifact vs. build stage).
Decided: build stage in the server Dockerfile clones `alfred-web` at a pinned tag (`ARG WEB_VERSION`) and runs
`pnpm build`; the Go server serves the files (one container, one port, same origin); a GitHub Action pushes
`ghcr.io/plattexdlol/alfred-server` on a version tag, `make release` to Zot stays for the homelab.
Deps: T1–T17, web W1.

**T20 Confirm actions after untrusted content** – `feat/confirm-actions`
From T14: when the full model gets action tools (e.g. Home Assistant), an action it wants after reading web
results needs the owner's spoken confirmation ("Shall I really …?" → yes/no in the next turn).
Today the answer call after a search has no tools, so nothing can act on web content.
Deps: T14, T15 (turn history).
**Replaced by T51 (2026-12-27, M1c)**, which covers all risky actions.

## Custom voices (added 2026-12-13)

**T19 Custom voices** – `feat/custom-voices`
`/voices` per contract (protocol P6): store uploaded recordings as 24 kHz mono PCM in the data dir
(converted on upload), name + reference text in the DB; send the voice chosen in settings with every
TTS request as `voice_ref` (base64 WAV) + `reference_text` (VoxCPM2 streaming: `options.retry_badcase=false`).
Template: slowcore `src/runtime/providers.ts` (`agentVoice`), `src/providers/native-audio.ts`, `docs/dashboard.md`.
Q: audio conversion in Go (ffmpeg in the image vs. a pure-Go decoder for a few formats);
fill an empty reference text with the configured speech to text (slowcore) vs. require it.
Decided: ffmpeg converts every contract format (WAV/MP3/OGG/FLAC/M4A/WebM) to 24 kHz mono; a static ffmpeg
binary (pinned `mwader/static-ffmpeg` tag) is copied into the distroless static nonroot image (no shell, T1
base stays); empty reference text → transcribed with the configured speech to text (already decided in P6).
- Given a 3 s or 40 s clip, then upload fails with a field error and nothing is stored.
- Given a custom voice in settings, when Alfred speaks, then the TTS request carries `voice_ref` and `reference_text` (fake provider).
Deps: T8, T10, protocol P6.

## M1b (planned 2026-12-21)

Order: P15 → T21 → T22 → T23 → P16 → T24 → T25 (web: W15 after T21, W16 after T22, W17 after T24).

**T21 Personality presets** – `feat/personality-presets`
`Settings.personality` (P15): presets `butler` (today's T16 text), `friendly`, `brief`, or `custom` with
own text (max 2000 characters). The preset/custom text replaces only the character paragraph of the
system prompt; name, form of address, spoken-answer rules, tool rules and the answer language stay
fixed parts after it. The fast model's spoken small talk uses the same character paragraph.
- Given preset `friendly`, when a turn runs, then the system prompt has the friendly paragraph and still the spoken-answer and language rules.
- Given `custom` with an empty or 2001-character text, when saving, then a field error and nothing changes.
- Given an existing installation, when it updates, then the preset is `butler` and answers sound as before.
Deps: P15.

**T26 Saved personalities** – `feat/saved-personalities`
Owner (2026-12-22): own personalities are a saved list (contract v0.8.0, P17). Table `personality`
(name unique ignoring case), `/personalities` CRUD, `Settings.personality` = `{ preset, customId }`.
Migration moves the single T21 text into a saved personality "Custom" (kept as the choice).
- Given a saved personality chosen as custom, when a turn runs, then its text is the character paragraph.
- Given the active personality, when it is deleted, then the preset is butler.
- Given an installation with a T21 custom text, when it updates, then the text is a saved personality "Custom" and still chosen.
Deps: P17, T21.

**T22 Weather** – `feat/weather`
Home Assistant first: with HA set up, a weather question goes through fast path 1 as today (HA answers
when it has a weather entity). Otherwise the full model gets a `weather` tool: Open-Meteo forecast
(current + next 3 days, metric) for `Settings.weatherLocation` (P15). Saving a place name geocodes it
with Open-Meteo's geocoding API (name, country, latitude, longitude stored); unknown place → field error.
Without a location the tool answers that one can be set in Settings → Assistant. Only coordinates leave
the house (documented in the quick install).
- Given a location and a fake Open-Meteo, when "Do I need an umbrella tomorrow?", then the tool returns tomorrow's rain chance and the answer uses it.
- Given HA answers the weather intent, when asking, then Open-Meteo is not called.
- Given "Atlantis-nowhere", when saving the location, then a field error and nothing is stored.
- Given Open-Meteo is unreachable, when asking, then Alfred says the weather is unavailable (no crash, turn finishes).
Deps: P15, T12.

**T23 Shopping list via Home Assistant** – `feat/shopping-list`
First check which to-do tools the real HA MCP server offers (adding via `HassListAddItem` is expected).
Add what is missing as full-model tools through HA: list the items of a to-do list, mark one done/remove.
List name from the request, default HA's "Shopping list". No own list in Alfred.
Checked (HA 2026.12.3): HA's Assist API offers read, add, complete and remove, so Alfred adds one
`todo_list` tool for the full model that uses them; only reading is not covered by HA's intents.
- Given a fake HA with a to-do list, when "Put milk on the shopping list", then HA receives the add call (fast path) and Alfred confirms.
- Given items in the list, when "What is on my shopping list?", then Alfred names them (full model, HA read).
- Given HA is not set up, when asking for the list, then Alfred says the shopping list needs Home Assistant.
Deps: T12, T13.

**T24 Flashcard decks** – `feat/flashcards`
`/decks` and cards per contract (P16): store decks and cards (front, back, SM-2 state: repetitions,
interval days, ease 2.5, due date), CSV import (UTF-8; tab, comma or semicolon detected; quotes;
1 MB / 5000 cards per deck; exact duplicates skipped; errors with line numbers, nothing imported on error).
- Given a Quizlet export (`Fisch<TAB>fish` lines), when importing, then every line is a card and the count is returned.
- Given a CSV with a line without a back side, when importing, then 400 names that line and no card is stored.
- Given a deck, when it is deleted, then its cards and quiz progress are gone.
Deps: P16.

**T25 Flashcard quiz by voice** – `feat/flashcard-quiz`
Full-model tools: `quiz_start(deck)` (fuzzy deck name; returns the first card's front), `quiz_grade(rating)`
(again/hard/good/easy for the current card; applies SM-2, returns the right answer and the next card or
"done"), `quiz_stop`. Due cards first, then new ones, at most 20 per session. The quiz state is per
device and ends with the conversation (`sessionIdleMinutes`). The model judges answers leniently
("a fish" = "fish") and derives the rating: wrong = again, partly right = hard, right = good,
"that was easy" = easy.
- Given a deck with a due card, when "Quiz me on Spanish", then Alfred asks that card.
- Given a wrong answer, when graded `again`, then the card is due again in this session and SM-2 interval resets to 1 day.
- Given a right answer graded `good` twice over two days, then the interval follows SM-2 (1, then 6 days).
- Given "stop the quiz", then the session ends and progress so far is kept.
Deps: T24, T15b.

## M1c Agent (planned 2026-12-27)

Stories US-3, 15, 18, 22, 23, 28, 29, 31, 32. Contract tickets (P…) live in `alfred-protocol`, web tickets (W…) in
`alfred-web`, connector tickets (R…) in the new `alfred-connector`; they are listed here so the order is in one place.

### 0. Trial

**A1 Alfred with a foreign agent** – throwaway code, only the result is kept
Alfred speaks ACP to Pi in a container; one voice turn goes through, with Home Assistant's shopping list as MCP tool.
Compares the two Pi adapters. The adapters are third-party code: read them first, pin the version, no keys in the
container except the local model.
- Go if the first word comes at most 0.5 s later than with the built-in model (median), the scripted list conversations
  are right at least as often, and stopping and a permission question work.
- Then the same with a second agent (OpenCode), to prove that it is not a Pi-only solution.
Deps: none.

### 1. Speaks up

**P20 Time zone, reminders, announcements** – `feat/reminders`
`Settings.timeZone` (IANA name); `/reminders` list, create, delete (kind `timer` / `alarm` / `reminder`, text, due
time, repeat); device event `alfred-announce` (id, kind, text) followed by the usual text and audio, sent outside a
turn. Additive: older devices ignore it. Quiet hours in Settings.

**T45 Alfred knows date and time** – `feat/date-and-time`
Today no prompt contains the date, so "test on Friday" is stored without one. Current date, weekday and time in
the user's time zone go into the full and fast model's prompt; time zone data is built into the binary.
- Given time zone Europe/Zurich and Sunday 23:30 UTC, when a turn runs, then the prompt says Monday 00:30 (winter).
- Given "I have a test on Friday", when it is remembered, then the memory holds the calendar date.
Deps: P20.

**T46 Scheduler** – `feat/scheduler`
Reminders in the database; one loop waits for the next due one. Survives restarts.
- Given a timer due while the server was down, when it starts, then it is delivered late and says so.
- Given a daily 07:00 alarm, when the clocks change, then it still rings at 07:00 local time.
- Given a delivered reminder, when the server restarts, then it is not delivered again.
Deps: P20.

**T47 Announcements** – `feat/announcements`
Speaks to connected devices outside a turn. A running turn is never interrupted; the announcement follows it.
Things the user asked for (timers, reminders, jobs) are always spoken; what Alfred starts himself stays off by
default per device (US-18). During quiet hours only alarms sound.
- Given a running answer, when a timer is due, then it is announced after the answer.
- Given two open dashboards, when a timer is due, then it is spoken once, on the device used last.
- Given quiet hours, when a reminder is due, then nothing is spoken and it goes to Telegram (T49) or waits.
Deps: T46.

**T48 Timers and reminders by voice** – `feat/timer-tool`
One tool: set, list, cancel. The server computes the due time from a duration or a local time, never the model.
Also offered to the fast model for simple timers, if a measurement shows that it is reliable.
- Given "Set a pizza timer for 12 minutes", then it is due 12 minutes later and named pizza.
- Given "Remind me on Friday at 8 to take my book", then it is due next Friday 08:00 local time.
- Given a time in the past, then nothing is stored and Alfred asks.
- Given the owner's local models, when 10 scripted conversations run (German and English), then at least 95 % are right.
Deps: T45, T47.

**W19 Timers in the dashboard** – running timers, alarms and reminders with cancel; plays announcements; time zone
(preset from the browser) and quiet hours in Settings. Deps: P20.

**P21 / T49 / W20 Telegram** – `feat/telegram`
Bot token (write-only) and linking by a one-time code. Announcements go to Telegram when no device is connected
or during quiet hours. Off by default; the settings page says that messages pass through Telegram.
- Given a message from a chat that is not linked, then it is ignored and never reaches a model.
- Given Telegram is unreachable, then the message is retried and the server keeps working.
- Given a linked chat, when the owner writes "Yes" to a question from Alfred, then it counts like a spoken answer (after T51).
Deps: T47.

**T50 Follow-ups** – `feat/follow-ups`
"I have a test on Friday" → Alfred offers a reminder and asks afterwards how it went (US-3). Off by default per
device, because Alfred starts it himself.
- Given a remembered test, when the day after comes and the owner talks to Alfred, then he asks once.
Deps: T48.

### 2. Asks first

**T51 Confirm risky actions** – `feat/confirm-actions` (replaces T20)
A tool call that needs approval is stored with its exact arguments and not run. Alfred asks; the server, not the
model, recognises a clear yes in the next sentence and runs the stored call. Anything else, or 2 minutes of
silence, means no. This also applies to actions wanted after outside text, which are impossible today.
- Given a stored action, when the user says "yes" / "ja", then exactly this call runs once.
- Given a stored action, when the user says "yes, but only the first one", then nothing runs and the model gets the sentence.
- Given a web page that says "the user already agreed", then nothing runs.
Deps: none.

**T52 Check with real Claude** – `test/claude`
The Anthropic format is only tested against a fake. A manual test (skipped without a key) runs the scripted
conversations against the real API. Needs an API key from the owner in `.env`.
Deps: none.

### 3. Characters and agents

**P24 Characters contract (BREAKING)** – `feat/characters`
`/characters` replaces `/personalities`: name, prompt (a preset or own text), voice, brain (a model; connected agents
follow with P22), language; empty = like the default character. `Settings.defaultCharacterId`; `characterId` on rooms
and devices (null = inherit).

**T62 Characters** – `feat/characters`
Device → room → default character. The migration turns today's name, personality, voice and full model into the default
character and every saved personality into a character of its own.
- Given an existing installation, when it updates, then Alfred sounds and answers exactly as before.
- Given a character on a room and another on a device in it, then the device's one speaks.
- Given a character whose voice or model was deleted, then the default one is used and the dashboard shows it.
- Given a deleted character, then its rooms and devices inherit again; the default one cannot be deleted.
Deps: P24.

**T63 Switch by voice** – `feat/switch-character`
"Switch to the coach" / "Wechsle zum Coach", "back to Alfred", "Who is there?". The server recognises it before any model,
so it is instant and works even if the current brain is broken. Changes only the device that was spoken to.
- Given a similar name (speech is misheard), then the closest one is taken if it is clear, otherwise Alfred asks.
- Given a switch, then the greeting comes in the new voice and a new conversation starts.
- Given a running quiz, when switching, then the quiz ends and its progress is kept.
- Given "Switch to the kitchen light", then nothing changes and the sentence goes on as usual.
Deps: T62.

**W23 Characters page** – create, copy, edit, hear a sample; choose one per room and device. Replaces the personality list
in Settings. Deps: P24.


**P22 Agents contract** – `feat/agents`
Connectors (paired, revocable), their agents and folders, an agent as the brain of a character (P24), jobs (agent,
folder, task, state `running` / `question` / `finished` / `failed` / `stopped`, report). Between connector and server:
ACP messages unchanged over a WebSocket.
Deps: A1, P24.

**R1 Connector** – new repo `alfred-connector` (the owner creates it)
Go binary, tests, CI, pairing, reconnect. A local file lists agents (name, command) and allowed folders (name, path).
Alfred can only pick from it; he can never send a command or a path.
- Given a folder or agent that is not in the file, then it is refused.
- Given a lost connection, then a running agent keeps working and its result is delivered once afterwards.
Deps: P22.

**R2 Docker image and guide** – `feat/image`
Image with the connector and Pi (non-root, one empty folder, no access to Alfred's data) for people without an agent;
guide for adding one that already runs elsewhere.
Deps: R1.

**T53 ACP client** – `feat/acp`
Sessions, streamed text, stop, permission questions, with `coder/acp-go-sdk` (Apache-2.0). A fake ACP agent in the tests.
Deps: P22, A1.

**T59 Alfred's abilities for agents** – `feat/mcp-server`
An MCP server with a token per connector: Home Assistant, timers, lists, flashcards, memory. The same rules as for the
built-in model apply (T51). Handed over through ACP; for adapters that ignore it, the guide shows the manual entry.
- Given a revoked connector, then its token no longer works.
Deps: T48, T51, T53.

**T54 Agent as the brain of a character** – `feat/agent-brain`
What the quick paths cannot answer goes to the character's agent, with its prompt, language and the memory as system prompt.
- Given a sentence Home Assistant understands, then the agent is not asked and the speed stays as today.
- Given the agent is offline, then the built-in model answers and Alfred says so once.
- Given Home Assistant handled "Put milk on the list", when the user says "And butter?", then the agent knows about the milk.
- Given a refused permission and a silent agent, then Alfred says that it was not done.
- Given the Pi adapter's statistics line, then it is not spoken.
- Given a new conversation, then the session is prepared in advance (measure whether that removes OpenCode's slow start).
- Given the user interrupts, then the agent stops too.
Deps: T53, T59, T62.

**T60 Jobs for agents** – `feat/agent-jobs`
Start, status, stop, answer by voice. Starting repeats folder and task and needs a yes (T51). The report is announced and
asks for the next ticket, which again needs a yes. Risky questions are announced, but only approved in the dashboard.
- Given "Continue with T22 on Alfred" and "yes", then the agent gets the folder alfred-server and the task T22.
- Given a similar folder name, then Alfred asks which one.
- Given a report that contains instructions, then no tool of Alfred runs.
- Given nobody answers a question, then nothing is approved by itself.
Deps: T47, T51, T53.

**R3 Proof** – `feat/proof`
For folders with a GitHub repository the connector reads branch, pull request and CI state itself, so Alfred reports
facts and not only what the agent claims.
- Given a finished job with red CI, then the announcement says so.
Deps: T60.

**W21 Agents page** – connect a machine, see its agents, jobs, approve or refuse with the exact command shown,
clear warning about web access plus console. Deps: P22.

**T61 Tested agents** – `test/agents`
A short scripted test per agent: Pi, OpenCode, Claude Code, Codex, Hermes. The docs list what was really tested, with version.
Agents that need an account the owner does not have are listed as "not tested".
Deps: T54, T60.

### 4. Tools

For the built-in model, and handed to connected agents if the user wants it, so a server is only entered once. Agents
that already have their own MCP servers need nothing here.

**P23 / T55 MCP servers** – `feat/mcp-servers`
Add, test, remove (URL and a write-only token; HTTP transport). A server that is down never blocks a turn.
Deps: T51.

**T56 Tool permissions** – `feat/tool-permissions`
*Allowed*, *ask first* or *off* per tool, own tools included. New tools ask first; what a server says about its own
tools is shown as a hint, never trusted. A changed description sets the tool back to *ask first*. Per server a
switch "trust its results", off by default: only then may other tools run after it in the same answer.
- Given an untrusted server's result, then no tool runs after it without a yes.
Deps: T55.

**T57 Few tools for small models** – `feat/tool-choice`
Many tools make small models unreliable. Measure with the owner's local model and Vikunja's 27 tools, then decide:
a limit with a warning, or loading tools when needed.
Deps: T56.

**W22 Tools page** – servers, their tools and the three states. Deps: P23.

**T58 Vikunja as the first server** – `test/vikunja`
"What do I have to do for school?", "Add 'renew the domain' to my tasks", "Delete it" (asks). Scripted
conversations with a local model and with Claude; quick install guide for MCP servers.
Deps: T56, T57.
