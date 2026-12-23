package configured

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/platteXDlol/alfred-server/internal/homeassistant"
	"github.com/platteXDlol/alfred-server/internal/llm"
)

const handOver = "hand_to_full_model"

// unreachable is spoken when a command's HA tool call fails.
const unreachable = "Home Assistant is not reachable."

var handOverTool = llm.Tool{
	Name:        handOver,
	Description: "Hand the request to the full model: questions, conversation and anything that is not controlling the home.",
	Schema:      json.RawMessage(`{"type":"object","properties":{}}`),
}

// fastPath is fast path 2: one fast-model call with the HA tools plus hand_to_full_model.
// handled=false sends the text on to the full model. Each HA step gets its own
// short session with the 3 s limit, so the model calls between them do not count.
func (m *Models) fastPath(ctx context.Context, user string, onDelta func(string) error) (handled bool, err error) {
	tools, err := m.haTools(ctx)
	if err != nil {
		slog.Warn("fast path 2 skipped: Home Assistant tools", "err", err)
		return false, nil
	}
	system := m.system + " You control the user's home with the given tools. For anything else, call " + handOver + "."
	reply, err := llm.Complete(ctx, m.fast, m.fastModel, system, user, append(tools, handOverTool))
	switch {
	case ctx.Err() != nil:
		return true, ctx.Err()
	case err != nil:
		slog.Warn("fast path 2 skipped: fast model", "err", err)
		return false, nil
	}
	for _, c := range reply.Calls {
		if c.Name == handOver {
			return false, nil
		}
	}
	if len(reply.Calls) == 0 {
		if m.fastAnswers && strings.TrimSpace(reply.Text) != "" {
			return true, onDelta(reply.Text)
		}
		return false, nil
	}
	results, nothing, err := m.haCall(ctx, reply.Calls)
	if err != nil {
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		slog.Warn("Home Assistant tool call failed", "err", err)
		return true, onDelta(unreachable)
	}
	if nothing {
		m.haUnknown = true
		return false, nil
	}
	// Second call: the result as plain text, so it streams like any answer and needs no
	// provider-specific tool-result messages. It may still hand over when HA knew nothing that
	// answers the request (T29: a weather question read the home's state and found no weather).
	prompt := fmt.Sprintf("The user said: %q\nYou used Home Assistant:\n%s\nTell the user the result in one short sentence. "+
		"If this result does not answer what the user asked, call %s instead.", user, results, handOver)
	said := false
	calls, err := llm.StreamTools(ctx, m.fast, m.fastModel, m.system, []llm.Message{{Role: "user", Content: prompt}}, []llm.Tool{handOverTool}, func(d string) error {
		said = said || strings.TrimSpace(d) != ""
		return onDelta(d)
	})
	if err == nil && !said && slices.ContainsFunc(calls, func(c llm.ToolCall) bool { return c.Name == handOver }) {
		return false, nil // nothing spoken yet, so the full model can answer cleanly
	}
	m.usedHomeAssistant(user)
	return true, err
}

func (m *Models) haTools(ctx context.Context) ([]llm.Tool, error) {
	ctx, cancel := context.WithTimeout(ctx, homeassistant.TurnTimeout)
	defer cancel()
	s, err := homeassistant.Connect(ctx, m.ha.URL, m.ha.Token)
	if err != nil {
		return nil, err
	}
	defer func() { _ = s.Close() }()
	list, err := s.Tools(ctx)
	if err != nil {
		return nil, err
	}
	tools := make([]llm.Tool, 0, len(list)+1)
	for _, t := range list {
		schema, err := json.Marshal(t.InputSchema)
		if err != nil {
			return nil, err
		}
		tools = append(tools, llm.Tool{Name: t.Name, Description: t.Description, Schema: schema})
	}
	return tools, nil
}

// haCall runs the calls in order in one session; results are one line per call. nothing = it only
// read the state of the home and HA found no matching device, so HA cannot answer (T33). A failed
// command is not "nothing": the user must hear about it.
func (m *Models) haCall(ctx context.Context, calls []llm.ToolCall) (results string, nothing bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, homeassistant.TurnTimeout)
	defer cancel()
	s, err := homeassistant.Connect(ctx, m.ha.URL, m.ha.Token)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = s.Close() }()
	var out strings.Builder
	nothing = true
	for _, c := range calls {
		res, err := s.Call(ctx, c.Name, c.Args)
		if err != nil {
			return "", false, err
		}
		// Newer HA versions prefix the name with "homeassistant__".
		nothing = nothing && strings.HasSuffix(c.Name, "GetLiveContext") && strings.HasPrefix(res, "Error: ")
		fmt.Fprintf(&out, "- %s %s → %s\n", c.Name, c.Args, res)
	}
	return out.String(), nothing, nil
}
