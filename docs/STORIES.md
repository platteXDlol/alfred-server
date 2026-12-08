# Alfred – personas and user stories (draft, validated batch by batch)

## Goal
Alfred is a local-first home assistant for anyone, with control over everything:
smart home (Home Assistant MCP), web search, memory, and control of desktop and phone.
Runs on Windows, Linux, phone and ESP32 (mic + speaker). Visible as a 3D model on the
phone (Pepper's ghost) and a 2D desktop buddy / circle / wave on the desktop.
Simple commands take seconds; deep questions may take longer.

## Architecture requirement (from user, 2026-12-07)
- Multiple repos: **one backend**, **one main frontend**, and **separate add-on repos**
  (e.g. desktop buddy, Pepper's ghost phone app, ESP32 firmware).
- A normal user sets up only the backend, then adds whatever devices they want
  (desktop, phone, or just an ESP32). Everything can be combined if needed.
- Consequence: add-ons talk to the backend only via a documented, versioned protocol/API.

## Personas
- **Master** – the owner (learning IT, homelab, AI PC, phone, desktop, games + Discord).
  Wants Alfred as a character and butler: remembers his life, reminds him, helps him study.
- **Household member** – non-technical, voice only (lights, timers, weather, quick questions).
  Never opens settings; expects it to just work.
- **Self-hoster** – somewhat technical, installs Alfred at home with Docker, adds Home
  Assistant and devices. Wants local first, no cloud requirement.

## Batch 1 (validated)
- **US-1 Fast commands** – Household member: "Alfred, light on in the kitchen" → device
  switches ≤ 1.5 s after end of speech, short confirmation or sound; no web search/thinking.
- **US-2 Deep questions** – Master: researched answer with web search, sources on request;
  up to ~15 s, immediate filler so he is never silent.
- **US-3 Remembers and follows up** – Master: saves events ("test on Friday"), reminds
  3 days before, asks "How was your test today, Master?"; "What do you know about me?"
  and "forget X" work.
- **US-4 Flashcards** – Master: voice quiz like Quizlet ("What is Fisch in English?"),
  checks answer, gives the correct one, repeats wrong cards more often.
  Open: how decks get in.
- **US-5 Easy install** – Self-hoster: talking to Alfred in < 30 min; browser setup
  wizard (account, models local or API, voice, Home Assistant), no config file editing;
  fully local possible, cloud optional.

## Batch 2 (validated with changes)
- **US-6 Visibly works like a human** – Master: Alfred opens Word and types visibly
  (mouse/cursor move, letter by letter). Human-style typing is a **setting (on/off)**.
  "Alfred, stop" or moving the mouse stops him at once.
  **Permissions live in a file**: allow-list per action/app (e.g. "open any file" or
  "only Word, YT Music, Discord"); risky actions (send, delete, buy, close unsaved) ask first.
- **US-7 Open apps and media** – Master: "Play Numb on YT Music" → plays in ~5 s on the
  device I talk to (or the named one); follow-ups louder/next/pause.
- **US-8 Multi-step tasks** – Master: "Let's play Valorant with the boys" → game +
  Discord + join voice channel; reports failed steps and asks; routines saved by name.
- **US-9 Desktop presence** – Master: 2D buddy **or circle/wave, both can float over all
  windows** (or circle/wave in a small app window); draggable, click-through, shows
  idle/listening/thinking/talking/acting. **Windows, Linux and macOS.**
- **US-10 3D Alfred on the phone** – Master: 3D model with lip sync, emotions, gestures,
  **idle animations**; Pepper's ghost mode (black, mirrored, fullscreen); own VRM model.
  **Switches clothes** and shows **scenes** (e.g. while telling a story).
  **Context-aware**: e.g. cold outside (from Home Assistant) → warm clothes, sitting by a fire.

## Batch 3 (validated with changes)
- **US-11 Jump phone → screen** – Master: "Alfred, come to my PC" → 3D model jumps off
  the phone and lands on the desktop as 2D buddy; conversation continues; "come back"
  works; only one active Alfred at a time. **Direction must match the real layout**: Alfred
  knows where the phone stands relative to the screen (e.g. phone left of monitor → he
  leaves the phone to the right and enters the screen from the left edge).
- **US-12 ESP32 satellite** – Self-hoster: connect in dashboard in minutes, no compiling;
  local wake word; knows its room ("light on" = this room); closest device answers.
- **US-13 Knows who's talking** – Household member: voice recognition, per-person name,
  memory, reminders; roles admin/member/guest; unknown voice = guest.
  **Priority: optional (Could), not required for v1.**
- **US-14 Local first and private** – Self-hoster: all features offline with local models
  (except web search); audio discarded by default; memory/conversations visible,
  exportable, deletable; cloud providers a visible per-feature choice.
- **US-15 Everyday features** – Household member: named timers per room, alarms, weather,
  "Good morning" briefing (weather, appointments, reminders), shared shopping list synced
  with Home Assistant to-do.

## Batch 4 (validated with changes)
- **US-16 Controls the phone** – Master: open apps, music, messages, calls, alarms; same
  permission file as US-6; reads messages back before sending unless allowed; reads
  important notifications on request.
- **US-17 Personality** – Master: steady character with emotions in voice and model;
  **personality is customizable, with presets** (butler etc.); name, voice, form of address
  ("Master") configurable. **Preset details defined later.**
- **US-18 Speaks on his own** – **off by default, enabled per room/device.** Only speaks
  proactively when he knows the person is there: within a configured schedule
  (days/times), **and** presence is likely – person talked to him in the last 30 min, or a
  presence sensor/camera (via Home Assistant) reports them in the room. Used for reminders,
  follow-ups, timers, important HA events. Quiet hours / Do not disturb; alarms and
  emergencies (smoke) always allowed.
- **US-19 Updates and backups** – Self-hoster: pull image + restart, automatic migrations,
  version/update shown; one-click backup/restore (settings, memory, cards, routines,
  permissions); optional daily backup; device/server version mismatch shown.
- **US-20 Child mode** – Household member (parent): child per person/device, safe answers,
  no PC/phone control, no buying, filtered search, allowed hours, history.
  **Priority: Could** (needs US-13).

## Decisions after batch 4
- Main frontend = web dashboard. One desktop add-on (control + look).
- **Two phone apps**: Pepper's ghost app shows only the 3D character; the phone assistant
  app shows a circle only when spoken to (like Gemini) and controls the phone.
- No hosted service; providers via API/MCP, user picks local or cloud. English only in v1.

## Batch 5 (draft)
- **US-21 Modular setup** – Self-hoster: install only the backend, then add any device
  (desktop, phone, ESP32) independently; each add-on is its own repo/release, pairs with
  the backend, and works without the others; all together they cooperate (handover, rooms).
