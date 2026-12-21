package configured

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/platteXDlol/alfred-server/internal/conversations"
	"github.com/platteXDlol/alfred-server/internal/llm"
	"github.com/platteXDlol/alfred-server/internal/provider"
)

// Conversations stores what was said with a device (T15b).
type Conversations interface {
	Current(ctx context.Context, deviceID string, now time.Time, idle time.Duration) ([]conversations.Exchange, error)
	Add(ctx context.Context, deviceID string, idle time.Duration, e conversations.Exchange) error
}

const (
	defaultContext = 8192 // tokens, when the provider does not tell
	charsPerToken  = 4    // rough estimate, no tokenizer per model
)

// contextCache keeps detected sizes for 10 minutes, so not every turn asks the provider.
var contextCache sync.Map // "base|model" → cachedSize

type cachedSize struct {
	n  int
	at time.Time
}

// contextSize is the override, else the provider's answer, else defaultContext.
func contextSize(ctx context.Context, c provider.Conn, key, model string, override int) int {
	if override > 0 {
		return override
	}
	if v, ok := contextCache.Load(key); ok && time.Since(v.(cachedSize).at) < 10*time.Minute {
		return v.(cachedSize).n
	}
	dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	n := c.ContextSize(dctx, model)
	cancel()
	if n <= 0 {
		n = defaultContext
	}
	contextCache.Store(key, cachedSize{n, time.Now()})
	return n
}

// fitHistory keeps the newest exchanges so that system prompt + history stay within half
// the context (Hermes' threshold); the rest is left for the question, tools and answer.
// shortcut: older exchanges are dropped, T15c compacts them instead.
func fitHistory(es []conversations.Exchange, system string, contextTokens int) []llm.Message {
	room := contextTokens/2*charsPerToken - len(system)
	start := len(es)
	for start > 0 {
		e := es[start-1]
		size := len(e.User) + len(assistantText(e))
		if size > room {
			break
		}
		room -= size
		start--
	}
	var msgs []llm.Message
	for _, e := range es[start:] {
		msgs = append(msgs, llm.Message{Role: "user", Content: e.User}, llm.Message{Role: "assistant", Content: assistantText(e)})
	}
	return msgs
}

// assistantText is the answer with its sources, so a later "what were your sources?" works.
func assistantText(e conversations.Exchange) string {
	if len(e.Sources) == 0 {
		return e.Answer
	}
	var b strings.Builder
	b.WriteString(e.Answer + "\n(Sources: ")
	for i, s := range e.Sources {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(s.Title + " – " + s.URL)
	}
	b.WriteString(")")
	return b.String()
}
