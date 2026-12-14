package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestRooms(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	r := a.do(c, "GET", "/rooms", "")
	expect(t, r, http.StatusOK, "")
	if r.list == nil || len(r.list) != 0 {
		t.Fatalf("rooms = %v, want []", r.list)
	}
	r = a.do(c, "POST", "/rooms", `{"name":" Living room "}`)
	expect(t, r, http.StatusCreated, "")
	id, _ := r.body["id"].(string)
	if r.body["name"] != "Living room" || !strings.HasPrefix(id, "room_") {
		t.Fatalf("created = %v", r.body)
	}
	r = a.do(c, "PATCH", "/rooms/"+id, `{"name":"Lounge"}`)
	expect(t, r, http.StatusOK, "")
	if r.body["name"] != "Lounge" || r.body["id"] != id {
		t.Fatalf("renamed = %v", r.body)
	}
	if r := a.do(c, "GET", "/rooms", ""); len(r.list) != 1 {
		t.Fatalf("rooms = %v", r.list)
	}
	expect(t, a.do(c, "DELETE", "/rooms/"+id, ""), http.StatusNoContent, "")
	expect(t, a.do(c, "DELETE", "/rooms/"+id, ""), http.StatusNotFound, "not_found")
	expect(t, a.do(c, "PATCH", "/rooms/"+id, `{"name":"X"}`), http.StatusNotFound, "not_found")

	fieldError(t, a.do(c, "POST", "/rooms", `{"name":""}`), "name")
	fieldError(t, a.do(c, "POST", "/rooms", `{"name":"`+strings.Repeat("r", 81)+`"}`), "name")
	fieldError(t, a.do(c, "PATCH", "/rooms/room_x", `{"name":"  "}`), "name")
}

// pairDevice creates a code as the owner and pairs a device with it (no session).
func (a *testAPI) pairDevice(owner *http.Client) response {
	a.t.Helper()
	r := a.do(owner, "POST", "/devices/pairing-codes", "")
	expect(a.t, r, http.StatusCreated, "")
	return a.do(a.client(), "POST", "/devices/pair", `{"code":"`+r.body["code"].(string)+`","name":"Desk","type":"desktop"}`)
}

func TestPairAndManageDevices(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	r := a.pairDevice(c)
	expect(t, r, http.StatusCreated, "")
	dev, _ := r.body["device"].(map[string]any)
	token, _ := r.body["token"].(string)
	id, _ := dev["id"].(string)
	if token == "" || !strings.HasPrefix(id, "dev_") || dev["online"] != false || dev["roomId"] != nil || dev["type"] != "desktop" {
		t.Fatalf("paired = %v", r.body)
	}

	r = a.do(c, "GET", "/devices", "")
	expect(t, r, http.StatusOK, "")
	if len(r.list) != 1 || strings.Contains(fmt.Sprint(r.list), token) {
		t.Fatalf("devices = %v (must not contain the token)", r.list)
	}

	room := a.do(c, "POST", "/rooms", `{"name":"Office"}`).body["id"].(string)
	r = a.do(c, "PATCH", "/devices/"+id, `{"name":"Desk PC","roomId":"`+room+`"}`)
	expect(t, r, http.StatusOK, "")
	if r.body["name"] != "Desk PC" || r.body["roomId"] != room {
		t.Fatalf("patched = %v", r.body)
	}
	fieldError(t, a.do(c, "PATCH", "/devices/"+id, `{"roomId":"room_missing"}`), "roomId")
	fieldError(t, a.do(c, "PATCH", "/devices/"+id, `{"roomId":42}`), "roomId")
	fieldError(t, a.do(c, "PATCH", "/devices/"+id, `{"name":""}`), "name")
	expect(t, a.do(c, "PATCH", "/devices/"+id, `{}`), http.StatusBadRequest, "invalid_input")

	r = a.do(c, "PATCH", "/devices/"+id, `{"roomId":null}`)
	expect(t, r, http.StatusOK, "")
	if r.body["roomId"] != nil || r.body["name"] != "Desk PC" {
		t.Fatalf("room cleared = %v", r.body)
	}

	expect(t, a.do(c, "DELETE", "/devices/"+id, ""), http.StatusNoContent, "")
	expect(t, a.do(c, "DELETE", "/devices/"+id, ""), http.StatusNotFound, "not_found")
	expect(t, a.do(c, "PATCH", "/devices/"+id, `{"name":"X"}`), http.StatusNotFound, "not_found")
}

// Acceptance (T6): given a used or expired code, then pairing returns 401.
func TestPairWithUsedCode(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	code := a.do(c, "POST", "/devices/pairing-codes", "").body["code"].(string)
	body := `{"code":"` + code + `","name":"Desk","type":"desktop"}`
	expect(t, a.do(a.client(), "POST", "/devices/pair", body), http.StatusCreated, "")
	expect(t, a.do(a.client(), "POST", "/devices/pair", body), http.StatusUnauthorized, "invalid_pairing_code")
}

func TestPairValidation(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	code := a.do(c, "POST", "/devices/pairing-codes", "").body["code"].(string)
	fieldError(t, a.do(a.client(), "POST", "/devices/pair", `{"code":"`+code+`","name":"","type":"desktop"}`), "name")
	fieldError(t, a.do(a.client(), "POST", "/devices/pair", `{"code":"`+code+`","name":"X","type":"toaster"}`), "type")
	// Invalid input must not use up the code.
	expect(t, a.do(a.client(), "POST", "/devices/pair", `{"code":"`+code+`","name":"X","type":"phone"}`), http.StatusCreated, "")
}

func TestDevicesNeedSession(t *testing.T) {
	a := newTestAPI(t)
	a.setup(a.client())
	for _, route := range []string{"GET /devices", "POST /devices/pairing-codes", "GET /rooms", "POST /rooms", "DELETE /devices/dev_x"} {
		method, path, _ := strings.Cut(route, " ")
		expect(t, a.do(a.client(), method, path, ""), http.StatusUnauthorized, "unauthorized")
	}
}

// fakePresence stands in for the live device connections (devicelink).
type fakePresence struct {
	online       map[string]bool
	disconnected []string
}

func (p *fakePresence) Online(id string) bool { return p.online[id] }
func (p *fakePresence) Disconnect(id string)  { p.disconnected = append(p.disconnected, id) }

func TestDeviceOnlineAndRevokeDisconnects(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	id := a.pairDevice(c).body["device"].(map[string]any)["id"].(string)
	a.presence.online[id] = true

	if r := a.do(c, "GET", "/devices", ""); r.list[0].(map[string]any)["online"] != true {
		t.Fatalf("devices = %v, want online", r.list)
	}
	if r := a.do(c, "PATCH", "/devices/"+id, `{"name":"Desk PC"}`); r.body["online"] != true {
		t.Fatalf("patched = %v, want online", r.body)
	}

	expect(t, a.do(c, "DELETE", "/devices/dev_unknown", ""), http.StatusNotFound, "not_found")
	if len(a.presence.disconnected) != 0 {
		t.Fatalf("disconnected %v for an unknown device", a.presence.disconnected)
	}
	expect(t, a.do(c, "DELETE", "/devices/"+id, ""), http.StatusNoContent, "")
	if fmt.Sprint(a.presence.disconnected) != "["+id+"]" {
		t.Fatalf("disconnected = %v, want [%s]", a.presence.disconnected, id)
	}
}
