// Package configured builds the models of a voice turn from the saved settings:
// which provider and model does speech to text, the answer and text to speech.
package configured

import (
	"context"
	"fmt"
	"io"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/llm"
	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/settings"
	"github.com/platteXDlol/alfred-server/internal/speech"
	"github.com/platteXDlol/alfred-server/internal/turn"
)

// Settings is the part of the settings store a turn needs.
type Settings interface {
	Get(ctx context.Context) (settings.Settings, error)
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
	system        string
}

var _ turn.Models = (*Models)(nil)

// Load reads the settings once per turn, so changes apply to the next turn.
// A job without a model gives *turn.NotConfiguredError.
func Load(ctx context.Context, st Settings, pr Providers) (*Models, error) {
	s, err := st.Get(ctx)
	if err != nil {
		return nil, err
	}
	m := &Models{system: systemPrompt(s)}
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
		if job.ref == nil {
			return nil, &turn.NotConfiguredError{Job: job.name}
		}
		c, err := pr.Conn(ctx, job.ref.ProviderID)
		if err != nil {
			return nil, fmt.Errorf("provider of the %s: %w", job.name, err)
		}
		*job.conn, *job.model = c, job.ref.Model
	}
	m.voice = s.Models.TextToSpeech.Voice
	return m, nil
}

// systemPrompt is the minimal prompt until the butler personality (T16).
func systemPrompt(s settings.Settings) string {
	p := "You are " + s.AssistantName + ", a voice assistant in the user's home."
	if s.FormOfAddress != "" {
		p += fmt.Sprintf(" Address the user as %q.", s.FormOfAddress)
	}
	return p + " Your answers are spoken aloud: answer briefly, in plain sentences, without markdown, lists or emojis."
}

// Transcribe implements turn.Models.
func (m *Models) Transcribe(ctx context.Context, pcm []byte, f audio.Format) (string, error) {
	return speech.Transcribe(ctx, m.stt, m.sttModel, pcm, f)
}

// Answer implements turn.Models; every turn stands alone (no history yet).
func (m *Models) Answer(ctx context.Context, user string, onDelta func(string) error) error {
	return llm.Stream(ctx, m.llm, m.llmModel, m.system, []llm.Message{{Role: "user", Content: user}}, onDelta)
}

// Speak implements turn.Models.
func (m *Models) Speak(ctx context.Context, text string) (audio.Format, io.ReadCloser, error) {
	return speech.Synthesize(ctx, m.tts, m.ttsModel, m.voice, text)
}
