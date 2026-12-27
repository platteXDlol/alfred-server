# Alfred – personas and user stories (draft, validated batch by batch)

## Goal
Alfred is a local-first home assistant for anyone, with control over everything:
smart home (Home Assistant MCP), web search, memory, and control of desktop and phone.
Runs on Windows, Linux, phone and ESP32 (mic + speaker). Visible as a 3D model on the
phone (Pepper's ghost) and a 2D desktop buddy / circle / wave on the desktop.
Simple commands take seconds; deep questions may take longer.

**In one sentence (owner, 2026-12-27):** everyone gets their own agent at home – as quick as Alexa for
small requests, and able to finish whole jobs with *their* tools (MCP servers) and *their* workflows.
Local first, but made for both local models and cloud models such as Claude.
Alfred himself stays small: he is the **layer** between people, rooms, devices and agents. Everyone plugs in
the agents they already use (Pi, OpenCode, Claude Code, Codex, Hermes, …) and keeps their workflows, skills
and MCP servers. Without any agent he still does the everyday things.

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
  emergencies (smoke) always allowed. Once there are room devices, he speaks in the room the person
  is in, only if the user turned that on (2026-12-27).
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
- No hosted service; providers via API/MCP, user picks local or cloud. English and German (changed 2026-12-27).

## Batch 5 (draft)
- **US-21 Modular setup** – Self-hoster: install only the backend, then add any device
  (desktop, phone, ESP32) independently; each add-on is its own repo/release, pairs with
  the backend, and works without the others; all together they cooperate (handover, rooms).

## Batch 6 (agent, validated 2026-12-27)
- **US-22 Connect tools** – Self-hoster: adds an MCP server in the dashboard, sees its tools and sets each
  one to *allowed*, *ask first* or *off*. New tools start as *ask first*. Alfred's own tools (e.g.
  flashcards) can be switched off on the same page.
- **US-23 Asks before risky actions** – Master: "Shall I really delete these 3 tasks?" → "Yes". Reading and
  adding are free; deleting, sending and changing ask. Anything but a clear yes means no. What runs is
  exactly what he asked about.
- **US-24 Long jobs** – Master: "Research laptops up to 1000 francs and tell me when you're done" → Alfred
  is free at once and reports later.
- **US-25 Scheduled jobs** – Master: "Every Sunday, tell me what's due next week."
- **US-26 Honest log** – Master: "What did you do today?" lists what really ran, not what the model
  remembers; undo where the tool allows it.
- **US-27 Hands-free** – Household member: says "Alfred" to the browser or PC, without a button.
- **US-28 Organizes my day** – Master: "What do I have to do for school?" from tasks (Vikunja first) and,
  later, a calendar.
- **US-29 Brings his own agent** – Self-hoster: adds an agent he already uses to Alfred, on any machine, and
  keeps its skills, MCP servers, permissions and login. Each character
  (US-32) thinks with the built-in model or with one of these agents. Nothing has to be rebuilt for Alfred.
- **US-31 Gives jobs to agents** – Master: "Continue with ticket T22 on Alfred" → Alfred repeats project and
  ticket, starts the agent there and is free again. It reports by itself when it is finished, stuck or has a
  question; a check every 5 minutes only covers a lost connection. Then: "The agent on the OpenCode LXC is
  finished with T22. Shall we continue with T23?" – **always asks** before the next ticket. "How far is he?" and
  "Stop him" work. Risky approvals only in the dashboard, with the exact command. Merging stays with the Master.
  Console tasks ("How full is the disk?") go the same way; Alfred himself has no console.
- **US-30 My workflows** – Master: his workflows and skills live in his agent and work through Alfred unchanged.
  Alfred has no skill or plugin system of his own. Fixed steps without a model are routines (US-8).
- **US-32 Characters** – Master: creates characters, each with its own name, prompt, voice and brain (a model or a
  connected agent). Every room has a character, a single device can differ: the butler in the living room, a study
  coach on the PC. "Alfred, switch to the coach" changes it on this device at once, and the new character greets in its
  own voice; "back to Alfred" works from every character. What a character leaves empty comes from the default one.
