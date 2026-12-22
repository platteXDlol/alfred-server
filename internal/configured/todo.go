package configured

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/platteXDlol/alfred-server/internal/homeassistant"
	"github.com/platteXDlol/alfred-server/internal/llm"
)

// todoTool gives the full model Home Assistant's to-do lists. One fixed tool instead of HA's own:
// listing those would cost every question an HA connection (up to 3 s when HA is down).
var todoTool = llm.Tool{
	Name:        "todo_list",
	Description: "The user's shopping list and other to-do lists in Home Assistant: read the open items, add items, mark items as done (complete) or delete them (remove).",
	Schema: json.RawMessage(`{"type":"object","properties":{
		"action":{"type":"string","enum":["read","add","complete","remove"]},
		"items":{"type":"array","items":{"type":"string"},"description":"Item names, for add, complete and remove"},
		"list":{"type":"string","description":"Name of the list; leave out for the shopping list"}},
		"required":["action"]}`),
}

// todoIntents are HA's intents per action; newer HA versions prefix the tool names with "todo__".
var todoIntents = map[string]string{"add": "HassListAddItem", "complete": "HassListCompleteItem", "remove": "HassListRemoveItem"}

// todo runs the tool call in one HA session and writes what happened to b.
func (m *Models) todo(ctx context.Context, raw json.RawMessage, b *strings.Builder) {
	b.WriteString("\nYou used the to-do list tool:\n")
	var args struct {
		Action string
		Items  []string
		List   string
	}
	intent, change := "", false
	err := json.Unmarshal(raw, &args)
	if err == nil {
		intent, change = todoIntents[args.Action]
	}
	switch {
	case err != nil || (!change && args.Action != "read"):
		b.WriteString("Error: action must be read, add, complete or remove, and items a list of names. Nothing was changed.\n")
		return
	case change && len(args.Items) == 0:
		b.WriteString("Error: no items given. Nothing was changed; ask the user which items.\n")
		return
	case !m.haReady():
		b.WriteString("The shopping list needs Home Assistant, which is not set up. Tell the user to set it up in Settings → Home Assistant.\n")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, homeassistant.TurnTimeout)
	defer cancel()
	failed := func(err error) {
		slog.Warn("to-do list failed", "err", err)
		fmt.Fprintf(b, "Failed: %s Tell the user briefly.\n", err)
	}
	s, err := homeassistant.Connect(ctx, m.ha.URL, m.ha.Token)
	if err != nil {
		failed(err)
		return
	}
	defer func() { _ = s.Close() }()
	tools, err := s.Tools(ctx)
	if err != nil {
		failed(err)
		return
	}
	reader, lists := todoLists(tools)
	if len(lists) == 0 {
		b.WriteString("Home Assistant shares no to-do list with Alfred. Tell the user to expose one to Assist in Home Assistant (Settings → Voice assistants → Expose).\n")
		return
	}
	list, ok := pickList(lists, args.List)
	if !ok {
		fmt.Fprintf(b, "No list matches. Nothing was changed. The lists are: %s. Ask the user which one.\n", strings.Join(lists, ", "))
		return
	}
	call := func(tool string, args map[string]string) bool {
		in, _ := json.Marshal(args) // a map of strings always encodes
		res, err := s.Call(ctx, tool, in)
		if err != nil {
			failed(err)
			return false
		}
		fmt.Fprintf(b, "- %s %s → %s\n", tool, in, res)
		return true
	}
	if !change {
		call(reader, map[string]string{"todo_list": list})
		return
	}
	i := slices.IndexFunc(tools, func(t *mcp.Tool) bool { return strings.HasSuffix(t.Name, intent) })
	if i < 0 {
		fmt.Fprintf(b, "This Home Assistant version cannot %s list items. Nothing was changed.\n", args.Action)
		return
	}
	for _, item := range args.Items {
		if !call(tools[i].Name, map[string]string{"name": list, "item": item}) {
			return
		}
	}
}

// todoLists finds HA's tool that reads to-do lists (todo_get_items, since 2026.12 todo__get_items)
// and the list names, which its schema enumerates.
func todoLists(tools []*mcp.Tool) (reader string, lists []string) {
	for _, t := range tools {
		if !strings.HasPrefix(t.Name, "todo_") || !strings.HasSuffix(t.Name, "_get_items") {
			continue
		}
		var schema struct {
			Properties struct {
				List struct{ Enum []string } `json:"todo_list"`
			}
		}
		if b, err := json.Marshal(t.InputSchema); err == nil {
			_ = json.Unmarshal(b, &schema) // unreadable = no lists
		}
		return t.Name, schema.Properties.List.Enum
	}
	return "", nil
}

// pickList returns HA's spelling of the wanted list (reading needs it exactly). Without a name
// it is the shopping list, or the only list there is.
func pickList(lists []string, want string) (string, bool) {
	want = strings.TrimSpace(want)
	if want == "" && len(lists) == 1 {
		return lists[0], true
	}
	if want == "" {
		want = "Shopping list" // HA's default name
	}
	i := slices.IndexFunc(lists, func(l string) bool { return strings.EqualFold(l, want) })
	if i < 0 {
		return "", false
	}
	return lists[i], true
}
