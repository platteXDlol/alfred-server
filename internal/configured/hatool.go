package configured

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/platteXDlol/alfred-server/internal/homeassistant"
	"github.com/platteXDlol/alfred-server/internal/llm"
)

// homeAssistantName is the full model's tool to act at home. What the fast paths did appears in the
// history under the same name, so the model sees a tool it really has (T37).
const homeAssistantName = "home_assistant"

func (m *Models) homeAssistantTool() llm.Tool {
	code := cmp.Or(m.language, "en")
	return llm.Tool{
		Name: homeAssistantName,
		Description: "Do something at the user's home through Home Assistant: switch or dim devices, control music. For shopping and to-do lists use todo_list. " +
			"Also for follow-ups such as \"and the bedroom too\": write the complete command. One command per call. " +
			"Only when the user asks for it; not for questions.",
		Schema: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{"request":{"type":"string",
			"description":"One short, complete command in the language %s, e.g. (in English) \"Turn on the kitchen light\""}},"required":["request"]}`,
			cmp.Or(languageNames[code], code))),
	}
}

// commandHome sends the model's sentence to HA's built-in commands, which only reach devices
// shared with Assist, and writes the outcome to b. action = something was done and b only confirms it; answer = b holds
// HA's answer to a question.
func (m *Models) commandHome(ctx context.Context, raw json.RawMessage, b *strings.Builder) (action, answer bool) {
	var args struct{ Request string }
	_ = json.Unmarshal(raw, &args) // unreadable = empty
	request := strings.TrimSpace(args.Request)
	fmt.Fprintf(b, "\nYou asked Home Assistant: %q\n", request)
	if request == "" {
		b.WriteString("Error: no command given, nothing was done. Tell the user.\n")
		return false, false
	}
	if severalListItems(request) {
		b.WriteString("Nothing was done: Home Assistant would make one entry out of this. Use todo_list with one name per item.\n")
		return false, false
	}
	ctx, cancel := context.WithTimeout(ctx, homeassistant.TurnTimeout)
	defer cancel()
	reply, err := homeassistant.Converse(ctx, m.ha.URL, m.ha.Token, cmp.Or(m.language, "en"), request)
	switch {
	case err != nil:
		slog.Warn("Home Assistant command failed", "err", err)
		fmt.Fprintf(b, "Failed: %s It is not certain that anything was done. Tell the user briefly.\n", err)
	case !reply.Handled:
		b.WriteString("Home Assistant did not understand this or knows no such device; nothing was done. Tell the user that.\n")
	default:
		fmt.Fprintf(b, "Done. Home Assistant answered: %q\n", reply.Text)
		return !reply.Answer, reply.Answer
	}
	return false, false
}
