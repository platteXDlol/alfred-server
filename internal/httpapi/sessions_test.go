package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/conversations"
	"github.com/platteXDlol/alfred-server/internal/turn"
)

func addConversation(t *testing.T, a *testAPI) {
	t.Helper()
	e := conversations.Exchange{At: time.Now(), Path: turn.PathFullModel, User: "Who won?", Answer: "Norris.",
		Sources: []conversations.Source{{Title: "Race report", URL: "https://f1.example/r"}}}
	if err := conversations.NewStore(a.db).Add(context.Background(), "dev_desk", 15*time.Minute, e); err != nil {
		t.Fatal(err)
	}
}

// DELETE /sessions removes the conversations and the turns; memory files stay.
func TestDeleteSessions(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	addConversation(t, a)
	if _, err := a.db.Exec(`INSERT INTO turn (id, device_id, started_at, path, transcript) VALUES ('turn_x', 'dev_desk', '2026-12-21T09:00:00.000000000Z', 'full-model', 'Who won?')`); err != nil {
		t.Fatal(err)
	}
	expect(t, a.do(c, "PUT", "/memory/user", `{"content":"- Likes F1.\n"}`), http.StatusOK, "")

	r := a.do(c, "DELETE", "/sessions", "")
	expect(t, r, http.StatusNoContent, "")
	if r = a.do(c, "GET", "/turns", ""); len(r.list) != 0 {
		t.Errorf("turns after delete = %v", r.list)
	}
	all, err := conversations.NewStore(a.db).All(context.Background())
	if err != nil || len(all) != 0 {
		t.Errorf("conversations after delete = %v (%v)", all, err)
	}
	if r = a.do(c, "GET", "/memory/user", ""); r.body["content"] != "- Likes F1.\n" {
		t.Errorf("memory after delete = %v", r.body)
	}
	expect(t, a.do(a.client(), "DELETE", "/sessions", ""), http.StatusUnauthorized, "")
}

// The export is a zip with USER.md, MEMORY.md and conversations.json.
func TestExportMemory(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	addConversation(t, a)
	expect(t, a.do(c, "PUT", "/memory/user", `{"content":"- Likes F1.\n"}`), http.StatusOK, "")

	res, err := c.Get(a.srv.URL + "/api/v1/memory/export")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/zip" ||
		res.Header.Get("Content-Disposition") != `attachment; filename="alfred-memory.zip"` {
		t.Fatalf("status %d, headers %v", res.StatusCode, res.Header)
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		files[f.Name] = string(b)
	}
	if files["USER.md"] != "- Likes F1.\n" || files["MEMORY.md"] != "" || len(files) != 3 {
		t.Fatalf("files = %q", files)
	}
	var convs []conversations.Conversation
	if err := json.Unmarshal([]byte(files["conversations.json"]), &convs); err != nil || len(convs) != 1 ||
		convs[0].DeviceID != "dev_desk" || convs[0].Exchanges[0].Sources[0].URL != "https://f1.example/r" {
		t.Fatalf("conversations.json = %s (%v)", files["conversations.json"], err)
	}
}
