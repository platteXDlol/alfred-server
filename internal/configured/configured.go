// Package configured builds the models of a voice turn from the saved settings:
// which provider and model does speech to text, the answer and text to speech.
package configured

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/conversations"
	"github.com/platteXDlol/alfred-server/internal/flashcards"
	"github.com/platteXDlol/alfred-server/internal/homeassistant"
	"github.com/platteXDlol/alfred-server/internal/llm"
	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/settings"
	"github.com/platteXDlol/alfred-server/internal/speech"
	"github.com/platteXDlol/alfred-server/internal/turn"
	"github.com/platteXDlol/alfred-server/internal/voices"
	"github.com/platteXDlol/alfred-server/internal/weather"
)

// Settings is the part of the settings store a turn needs.
type Settings interface {
	Get(ctx context.Context) (settings.Settings, error)
	HomeAssistant(ctx context.Context) (settings.HAConnection, error)
	Search(ctx context.Context) (settings.SearchConnection, error)
}

// Voices reads uploaded custom voices (voices.Store).
type Voices interface {
	Get(ctx context.Context, id string) (voices.Voice, error)
	Audio(ctx context.Context, id string) ([]byte, error)
}

// Providers opens connections to stored providers.
type Providers interface {
	Conn(ctx context.Context, id string) (provider.Conn, error)
}

// Models implements turn.Models with the providers chosen in the settings.
type Models struct {
	stt, llm, tts provider.Conn
	sttModel      string
	llmModel      string
	ttsModel      string
	voice         string
	clone         *speech.Clone // custom voice; nil = the preset voice
	name          string        // of the assistant
	system        string
	ha            settings.HAConnection // fast paths 1 and 2; empty = not set up
	fast          provider.Conn         // fast path 2; fastModel "" = not set
	fastModel     string
	fastAnswers   bool                      // speak the fast model's plain-text reply instead of handing it over
	haUnknown     bool                      // Home Assistant was asked in this turn and found nothing
	search        settings.SearchConnection // web_search tool of the full model; Kind "" = off
	language      string                    // set answer language; "" = the user's
	place         *weather.Location         // weather tool of the full model; nil = no location set
	quiz          *flashcards.Quizzes       // flashcard quiz tools; nil = off
	thinkAnswer   bool                      // think also while wording the answer from tool results
	quizNow       *flashcards.Status        // the card the device's running quiz asks; nil = no quiz
	mem           Memory                    // memory tool of the full model
	memory        string                    // memory part of the full model's system prompt
	conv          Conversations             // where the exchanges of this device are stored
	deviceID      string
	idle          time.Duration           // a conversation ends after this much silence
	contextTokens int                     // of the full model
	history       []llm.Message           // newest exchanges of the conversation, word for word
	earlier       string                  // older exchanges, compacted for the system prompt
	sources       []conversations.Source  // web pages of this turn's answer
	tools         []conversations.ToolUse // tools used in this turn
}

var _ turn.Models = (*Models)(nil)

// Load reads the settings once per turn, so changes apply to the next turn.
// A job without a model gives *turn.NotConfiguredError; with Home Assistant set up
// the full model is optional (Answer reports it when HA did not handle the text).
func Load(ctx context.Context, st Settings, pr Providers, mem Memory, conv Conversations, vs Voices, qz *flashcards.Quizzes, deviceID string) (*Models, error) {
	s, err := st.Get(ctx)
	if err != nil {
		return nil, err
	}
	m := &Models{name: s.AssistantName, system: systemPrompt(s), conv: conv, deviceID: deviceID, idle: time.Duration(s.SessionIdleMinutes) * time.Minute, place: s.WeatherLocation, quiz: qz}
	if qz != nil {
		m.quizNow = qz.Current(deviceID, m.idle)
	}
	if s.Language != nil {
		m.language = *s.Language
	}
	m.ha, err = st.HomeAssistant(ctx)
	if errors.Is(err, settings.ErrSecretUnreadable) {
		slog.Warn("Home Assistant token cannot be decrypted; fast path 1 is off", "err", err)
	} else if err != nil {
		return nil, err
	}
	m.search, err = st.Search(ctx)
	if errors.Is(err, settings.ErrSecretUnreadable) {
		slog.Warn("search API key cannot be decrypted; web search is off", "err", err)
	} else if err != nil {
		return nil, err
	}
	for _, job := range []struct {
		name  string
		ref   *settings.ModelRef
		conn  *provider.Conn
		model *string
	}{
		{"speech-to-text model", s.Models.SpeechToText, &m.stt, &m.sttModel},
		{"full model", s.Models.FullModel, &m.llm, &m.llmModel},
		{"text-to-speech model", s.Models.TextToSpeech, &m.tts, &m.ttsModel},
	} {
		if job.ref == nil && job.name == "full model" && m.haReady() {
			continue
		}
		if job.ref == nil {
			return nil, &turn.NotConfiguredError{Job: job.name}
		}
		c, err := pr.Conn(ctx, job.ref.ProviderID)
		if err != nil {
			return nil, fmt.Errorf("provider of the %s: %w", job.name, err)
		}
		*job.conn, *job.model = c, job.ref.Model
	}
	m.thinkAnswer = s.Models.FullModelThinking
	m.voice = s.Models.TextToSpeech.Voice
	if id := s.Models.TextToSpeech.CustomVoiceID; id != "" {
		m.clone = loadClone(ctx, vs, id)
	}
	if ref := s.Models.FastModel; ref != nil {
		if m.fast, err = pr.Conn(ctx, ref.ProviderID); err != nil {
			return nil, fmt.Errorf("provider of the fast model: %w", err)
		}
		m.fastModel, m.fastAnswers = ref.Model, s.Models.FastModelAnswers
	}
	// Only the full model gets the memory: the fast model stays small and quick.
	if m.llmModel != "" {
		if m.memory, err = memoryPrompt(ctx, mem); err != nil {
			return nil, err
		}
		m.mem = mem
		ref := s.Models.FullModel
		m.contextTokens = contextSize(ctx, m.llm, m.llm.BaseURL()+"|"+ref.Model, ref.Model, ref.ContextTokens)
		es, err := conv.Current(ctx, deviceID, time.Now(), m.idle)
		if err != nil {
			return nil, err
		}
		m.history, m.earlier = compact(es, m.system+m.memory, m.contextTokens)
	}
	return m, nil
}

// languageNames names the languages Alfred ships fillers for; models know the others by code.
var languageNames = map[string]string{"en": "English", "de": "German"}

// characters are the personality presets (T21); butler is the T16 text word for word.
var characters = map[string]string{
	"butler": "You are %s, the user's personal butler and voice assistant at home. " +
		"You are calm, loyal and discreet like a classic English butler: polite and slightly formal, " +
		"with an occasional dry, understated wit. Never servile, never sarcastic towards the user, never preachy.",
	"friendly": "You are %s, the user's friendly voice assistant at home. " +
		"You are warm, cheerful and casual, like a good friend who likes to help: natural and relaxed, " +
		"with a light sense of humour. Never pushy, never fake, never preachy.",
	"brief": "You are %s, the user's voice assistant at home. " +
		"Be as brief as possible: only the answer itself, no greetings, no small talk, no follow-up questions.",
	"custom": "You are %s, the user's voice assistant at home. Your character, as the user describes it: ",
}

// systemPrompt is the chosen character, then the fixed rules: form of address, spoken answers, language.
func systemPrompt(s settings.Settings) string {
	c, ok := characters[s.Personality.Preset]
	if !ok {
		c = characters["butler"]
	}
	p := fmt.Sprintf(c, s.AssistantName)
	if s.Personality.Preset == "custom" {
		p += s.Personality.Text
	}
	if s.FormOfAddress != "" {
		p += fmt.Sprintf(" Address the user as %q.", s.FormOfAddress)
	}
	p += " Your answers are spoken aloud: keep them short, usually one or two sentences, in plain sentences " +
		"without markdown, lists, emojis or read-out URLs."
	switch {
	case s.Language == nil:
		return p + " Answer in the language the user speaks."
	case languageNames[*s.Language] != "":
		return p + " Always answer in " + languageNames[*s.Language] + ", whatever language the user speaks."
	default:
		return p + fmt.Sprintf(" Always answer in the language with the ISO 639-1 code %q, whatever language the user speaks.", *s.Language)
	}
}

// Transcribe implements turn.Models.
func (m *Models) Transcribe(ctx context.Context, pcm []byte, f audio.Format) (string, error) {
	return speech.Transcribe(ctx, m.stt, m.sttModel, pcm, f)
}

func (m *Models) haReady() bool { return m.ha.URL != "" && m.ha.Token != "" }

// Answer implements turn.Models and stores the exchange (also a cut-off one), so the
// full model can follow up within the conversation.
func (m *Models) Answer(ctx context.Context, user string, onDelta func(string) error) (turn.Path, error) {
	at := time.Now()
	var said strings.Builder
	path, err := m.route(ctx, user, func(d string) error {
		said.WriteString(d)
		return onDelta(d)
	})
	if answer := strings.TrimSpace(said.String()); path != "" && answer != "" {
		// Own context: a turn cut off by barge-in is still stored.
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		e := conversations.Exchange{At: at, Path: path, User: user, Answer: answer, Sources: m.sources, Tools: m.tools}
		if err := m.conv.Add(sctx, m.deviceID, m.idle, e); err != nil {
			slog.Warn("could not store the exchange", "device", m.deviceID, "err", err)
		}
		cancel()
	}
	return path, err
}

// route picks who answers.
// Fast path 1: Home Assistant's built-in intents first; if HA does not handle the
// text, fails or is slow (3 s), fast path 2 (fast model with HA tools), then the full model.
// The fast model does not know the conversation, so it only gets its first sentence (T37).
// Several items for a list go straight to the full model, which adds them one by one (T42). The
// fast model gets no sentences about lists: it has one step and cannot read a list first (T44).
// Questions skip fast path 2, so a small model cannot change something at home by mistake (T36).
// During a flashcard quiz the full model judges every answer, so the fast paths are skipped.
func (m *Models) route(ctx context.Context, user string, onDelta func(string) error) (turn.Path, error) {
	if m.haReady() && (m.llmModel == "" || m.quizNow == nil && !severalListItems(user)) {
		haCtx, cancel := context.WithTimeout(ctx, homeassistant.TurnTimeout)
		reply, err := homeassistant.Converse(haCtx, m.ha.URL, m.ha.Token, cmp.Or(m.language, "en"), user)
		cancel()
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case reply.Handled:
			m.usedHomeAssistant(user)
			return turn.PathHomeAssistant, onDelta(reply.Text)
		case err != nil:
			slog.Warn("Home Assistant fast path skipped", "err", err)
		}
		starts := len(m.history) == 0 && m.earlier == ""
		if m.fastModel != "" && (m.llmModel == "" || starts && !listWord.MatchString(user) && !isQuestion(user, m.name)) {
			if handled, err := m.fastPath(ctx, user, onDelta); handled || err != nil {
				return turn.PathFastModel, err
			}
		}
	}
	if m.llmModel == "" {
		return "", &turn.NotConfiguredError{Job: "full model"}
	}
	return turn.PathFullModel, m.fullAnswer(ctx, user, onDelta)
}

// Speak implements turn.Models.
func (m *Models) Speak(ctx context.Context, text string) (audio.Format, io.ReadCloser, error) {
	return speech.Synthesize(ctx, m.tts, m.ttsModel, m.voice, m.clone, spoken(text))
}

// loadClone reads a custom voice once per turn, not per sentence. A voice that cannot be read
// (deleted meanwhile, file lost) falls back to the preset voice: a wrong voice beats no answer.
func loadClone(ctx context.Context, vs Voices, id string) *speech.Clone {
	v, err := vs.Get(ctx, id)
	if err != nil {
		slog.Warn("custom voice unavailable; using the provider's default voice", "voice", id, "err", err)
		return nil
	}
	pcm, err := vs.Audio(ctx, id)
	if err == nil {
		if len(pcm) > audio.MaxVoiceBytes { // stored before uploads were cut
			pcm, v.ReferenceText = pcm[:audio.MaxVoiceBytes], ""
		}
		var wav []byte
		if wav, err = audio.EncodeWAV(pcm, audio.VoiceFormat); err == nil {
			return &speech.Clone{WAV: wav, Text: v.ReferenceText}
		}
	}
	slog.Warn("custom voice recording unreadable; using the provider's default voice", "voice", id, "err", err)
	return nil
}
