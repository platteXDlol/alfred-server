# Quick install

From zero to Alfred's first spoken answer in about 30 minutes (most of it is downloading).

You need:
- A Linux machine (or Mac/Windows) with **Docker** and **Docker Compose v2**, about 4 GB of free RAM
  and 5 GB of disk.
- A **language model**: either [Ollama](https://ollama.com) on your network (for example
  `ollama pull qwen2.5:7b`), or an API key of a cloud provider (Anthropic, OpenAI, …).

Speech to text and text to speech run locally in [Speaches](https://speaches.ai), which the compose
file starts next to Alfred.

## 1. Start Alfred and Speaches

```sh
mkdir alfred && cd alfred
curl -fsSLO https://raw.githubusercontent.com/platteXDlol/alfred-server/main/compose.image.yml
docker compose -f compose.image.yml up -d
curl -fsS http://localhost:8080/api/v1/health   # {"status":"ok",...}
```

## 2. Download the voice models

Speaches downloads models on request. Speech to text (Whisper, many languages) and text to speech
(Kokoro):

```sh
curl -fsS -X POST http://localhost:8000/v1/models/Systran/faster-whisper-small
curl -fsS -X POST http://localhost:8000/v1/models/speaches-ai/Kokoro-82M-v1.0-ONNX
```

Each command returns when its download is done (a few minutes). Port 8000 is only open on this
machine, so run these on the Docker host.

## 3. Create your account

Open **http://localhost:8080** (or `http://<server-ip>:8080` from another computer). Alfred asks
for a username and a password: **Create account**. This is the only account; it owns Alfred.

## 4. Add the providers

**Providers → Add provider**, twice:

| Name | Kind | Base URL | API key |
|---|---|---|---|
| Speaches | OpenAI-compatible | `http://speaches:8000/v1` | empty |
| Ollama | OpenAI-compatible | `http://<ollama-ip>:11434/v1` | empty |

For a cloud model instead of Ollama, for example Anthropic: Kind **Anthropic-compatible**, Base URL
`https://api.anthropic.com`, and your API key (stored encrypted, never shown again).

Use the IP address of the Ollama machine, not `localhost`: inside the container, `localhost` is Alfred
itself. **Test** on each provider shows whether Alfred reaches it and which models it offers.

## 5. Choose the models

**Settings → Models**, then **Save**:

| Job | Provider | Model | Voice |
|---|---|---|---|
| Speech to text | Speaches | `Systran/faster-whisper-small` | |
| Text to speech | Speaches | `speaches-ai/Kokoro-82M-v1.0-ONNX` | e.g. `bm_george` (British) or `af_heart` |
| Full model | Ollama or your cloud provider | e.g. `qwen2.5:7b` | |

The fast model is optional (a small model for quick commands); leave it empty for now.

On a small CPU, speech to text is the slow part. Measured on 2 cores (Intel i5-9500) for a 2-second
question: `Systran/faster-whisper-small` about 6.5 s, `Systran/faster-whisper-base` about 2 s with
the same result. Download the base model like in step 2 and choose it if answers feel slow.

## 6. Talk

**Talk**, then hold the button (or the space bar), speak, let go. Alfred answers aloud. The very first
answer takes a little longer while Speaches loads its models. **Timings** shows how long each step took.

The browser only allows the microphone on **HTTPS or localhost**. On `http://<server-ip>:8080`
the Talk page cannot record. Either:
- open Alfred on the Docker host itself: `http://localhost:8080`, or
- from another computer, forward the port over SSH and open `http://localhost:8080` there:
  `ssh -L 8080:localhost:8080 you@server`, or
- put Alfred behind a reverse proxy with HTTPS (Traefik, Caddy). Pass the original `Host` header
  through (their default) and allow WebSocket upgrades.

## Next steps

- **Settings → Home Assistant**: address and a long-lived access token, so Alfred can switch lights
  and more. For the shopping list, expose the to-do list to Assist in Home Assistant
  (Settings → Voice assistants → Expose).
- **Settings → Web search**: SearXNG, Brave or Tavily for questions about current events.
- **Settings → Assistant → Weather location**: a town name for weather questions. If Home Assistant
  has a weather entity, it answers first; otherwise Alfred asks Open-Meteo (free, no key). Only the
  town name (once, when saving) and its coordinates leave the house.
- **Settings → Assistant → Personality**: Butler, Friendly, Brief or your own saved personalities.
- **Flashcards**: create a deck, add cards or import a CSV (Quizlet or Anki text export), then say
  "Quiz me on <deck>".
- **Devices**: pair speakers and apps with a pairing code (they connect to port 10700).

## Keep it running

- **Back up** the `alfred-data` volume: it holds the database and `secret.key`, which encrypts the
  stored keys and tokens. Without the key they cannot be read.
- **Update**: `docker compose -f compose.image.yml pull && docker compose -f compose.image.yml up -d`.
  The database is migrated on start. To update only on purpose, pin a version in the compose file
  (`ghcr.io/plattexdlol/alfred-server:0.4.0`).
- **Forgot the password**: `docker compose -f compose.image.yml exec alfred-server /alfred-server reset-password`.
- **Something is wrong**: `docker compose -f compose.image.yml logs alfred-server`.
