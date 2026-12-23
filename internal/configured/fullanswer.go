package configured

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/platteXDlol/alfred-server/internal/llm"
	"github.com/platteXDlol/alfred-server/internal/provider"
)

// maxToolSteps is how often the full model may call tools in one turn before it must answer.
const maxToolSteps = 5

// fullTools are the tools of the full model in this turn.
func (m *Models) fullTools() []llm.Tool {
	tools := append([]llm.Tool{memoryTool, sessionSearchTool, weatherTool, todoTool}, m.quizTools()...)
	if m.haReady() {
		tools = append(tools, homeStateTool)
		if m.quizNow == nil { // the answer "light" to a flashcard must not switch anything
			tools = append(tools, m.homeAssistantTool())
		}
	}
	if m.search.Kind != "" {
		tools = append(tools, webSearchTool)
	}
	return tools
}

// fullAnswer streams the full model's answer. The model may use tools step by step, e.g. read a
// list and then change it. Once a step brought in text from outside (the web, old conversations,
// names at home), it only gets one more request, without tools: nothing in that text can act.
func (m *Models) fullAnswer(ctx context.Context, user string, onDelta func(string) error) error {
	system := m.system + m.memory + m.earlier
	if m.quizNow != nil {
		system += quizPrompt(m.quizNow)
	}
	if m.haUnknown {
		system += "\n\nHome Assistant was asked and knows nothing about this. For a device or room at home, " +
			"tell the user that Home Assistant does not show you such a device. Otherwise answer it yourself or with your tools."
	}
	msgs := append(m.history[:len(m.history):len(m.history)], llm.Message{Role: "user", Content: user})
	question := len(msgs) - 1
	tools := m.fullTools()

	var spoken strings.Builder // of all steps: later ones must not repeat it (T28)
	gap := false               // a space is due before the next text
	say := func(d string) error {
		if gap && strings.TrimSpace(d) != "" {
			gap = false
			d = " " + strings.TrimLeft(d, " ")
		}
		spoken.WriteString(d)
		return onDelta(d)
	}
	run := toolRun{m: m, user: user, say: onDelta, did: map[string]bool{}}
	for step := range maxToolSteps {
		before := spoken.Len()
		calls, err := llm.StreamTools(ctx, m.llm, m.llmModel, system, msgs, tools, say)
		text := strings.TrimSpace(spoken.String()[before:])
		if se, ok := errors.AsType[*provider.StatusError](err); ok && text == "" &&
			(se.Code == http.StatusBadRequest || se.Code == http.StatusUnprocessableEntity) {
			slog.Warn("full model rejected tools; answering without them", "step", step, "err", err)
			break
		}
		if err != nil || len(calls) == 0 && (text != "" || step == 0) {
			return err
		}
		if len(calls) == 0 {
			break // silence after a tool: ask for an answer
		}
		used, final, err := run.calls(ctx, calls, strings.TrimSpace(spoken.String()) != "")
		if err != nil {
			return err
		}
		all := spoken.String()
		gap = strings.TrimSpace(all) != "" && !strings.ContainsAny(all[len(all)-1:], " \n")
		// The model thinks in the first step; carrying on and wording the results need no thinking (T38).
		m.llm.NoThinking = !m.thinkAnswer
		if final {
			break
		}
		msgs = append(msgs, llm.Message{Role: "assistant", Said: text, Used: used})
	}
	if run.results.Len() > 0 {
		// Plain text instead of tool messages, because providers may reject those without tools.
		msgs = msgs[:question+1]
		msgs[question].Content = user + "\n" + run.results.String()
		if all := strings.TrimSpace(spoken.String()); all != "" {
			msgs[question].Content += fmt.Sprintf("\nYou already said: %q. Continue from there; do not repeat it.", all)
		}
		msgs[question].Content += "\nNow answer the user."
	}
	return llm.Stream(ctx, m.llm, m.llmModel, system, msgs, say)
}

// toolRun runs the tool calls of one turn.
type toolRun struct {
	m        *Models
	user     string
	say      func(string) error
	results  strings.Builder // of all steps
	did      map[string]bool // changes made in this turn, so none runs twice
	searched bool
}

// calls runs the calls of one step and returns them with their results. final = the model must
// answer now, without tools: a result holds text from outside, or a quiz waits for the user.
func (r *toolRun) calls(ctx context.Context, calls []llm.ToolCall, said bool) (used []llm.ToolUse, final bool, err error) {
	m := r.m
	for _, c := range calls {
		var b strings.Builder
		keep := true // the result may stay in requests with tools
		key := c.Name + " " + string(c.Args)
		switch {
		case r.did[key]:
			b.WriteString("\nYou already did exactly this in this turn; it was not done again.\n")
		case c.Name == sessionSearchTool.Name:
			m.sessionSearch(ctx, r.user, c.Args, &b)
			keep, final = false, true
		case c.Name == weatherTool.Name:
			m.weather(ctx, &b)
		case m.quiz != nil && strings.HasPrefix(c.Name, "quiz_"):
			m.quizCall(ctx, c, &b)
			final = true
		case c.Name == todoTool.Name:
			m.todo(ctx, c.Args, &b)
			var args struct{ Action string }
			_ = json.Unmarshal(c.Args, &args)
			r.did[key] = args.Action != "read" // reading again after a change is fine
		case c.Name == homeAssistantName && m.haReady() && m.quizNow == nil:
			action, answer := m.commandHome(ctx, c.Args, &b)
			keep = !action && !answer // HA's reply may name songs: outside text
			final = final || answer   // "Done." alone would invite a made-up answer
			r.did[key] = true
		case c.Name == homeStateTool.Name && m.haReady():
			m.homeState(ctx, c.Args, &b)
			keep, final = false, true // names and media titles come from outside
		case c.Name == memoryTool.Name:
			fmt.Fprintf(&b, "\nYou used the memory tool: %s\n", editMemory(ctx, m.mem, c.Args))
			r.did[key] = true
		case c.Name == webSearchTool.Name && m.search.Kind != "" && !r.searched:
			r.searched = true
			if err := m.webSearch(ctx, r.user, c.Args, said, r.say, &b); err != nil {
				return nil, false, err
			}
			keep, final = false, true
		default:
			fmt.Fprintf(&b, "\nThe tool %q is not available; nothing was done with it. Do not claim that it was.\n", c.Name)
			r.results.WriteString(b.String())
			used = append(used, llm.ToolUse{Name: c.Name, Args: string(c.Args), Result: b.String()})
			continue // not a tool for the history
		}
		r.results.WriteString(b.String())
		result, stored := b.String(), b.String()
		if !keep {
			result, stored = "Done.", ""
		}
		used = append(used, llm.ToolUse{Name: c.Name, Args: string(c.Args), Result: result})
		m.used(c.Name, string(c.Args), stored)
	}
	return used, final, nil
}
