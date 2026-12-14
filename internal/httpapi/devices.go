package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/platteXDlol/alfred-server/internal/device"
)

func (a *server) listRooms(w http.ResponseWriter, r *http.Request) {
	list, err := a.devices.Rooms(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// roomName decodes and checks a RoomInput body; it writes the error and returns false if invalid.
func roomName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var in struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &in) {
		return "", false
	}
	name := strings.TrimSpace(in.Name)
	fields := map[string]string{}
	checkName(fields, name)
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return "", false
	}
	return name, true
}

func (a *server) createRoom(w http.ResponseWriter, r *http.Request) {
	name, ok := roomName(w, r)
	if !ok {
		return
	}
	room, err := a.devices.CreateRoom(r.Context(), name)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, room)
}

func (a *server) updateRoom(w http.ResponseWriter, r *http.Request) {
	name, ok := roomName(w, r)
	if !ok {
		return
	}
	room, err := a.devices.RenameRoom(r.Context(), r.PathValue("id"), name)
	writeResult(w, r, http.StatusOK, room, err)
}

func (a *server) deleteRoom(w http.ResponseWriter, r *http.Request) {
	writeResult(w, r, http.StatusNoContent, nil, a.devices.DeleteRoom(r.Context(), r.PathValue("id")))
}

func (a *server) listDevices(w http.ResponseWriter, r *http.Request) {
	list, err := a.devices.Devices(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	for i := range list {
		list[i].Online = a.presence.Online(list[i].ID)
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *server) createPairingCode(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusCreated, a.devices.NewPairingCode())
}

// pairDevice is public: the device has no session, the pairing code is its proof.
func (a *server) pairDevice(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	fields := map[string]string{}
	checkName(fields, in.Name)
	if !device.ValidType(in.Type) {
		fields["type"] = "Must be browser, desktop, phone, hologram or satellite."
	}
	if len(fields) > 0 { // checked before the code, so a typo does not use it up
		writeFieldErrors(w, fields)
		return
	}
	d, token, err := a.devices.Pair(r.Context(), in.Code, in.Name, device.Type(in.Type))
	if errors.Is(err, device.ErrInvalidCode) {
		writeError(w, http.StatusUnauthorized, "invalid_pairing_code",
			"The pairing code is unknown, used or expired. Create a new one in the dashboard.")
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"device": d, "token": token})
}

func (a *server) updateDevice(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name   *string         `json:"name"`
		RoomID json.RawMessage `json:"roomId"` // absent = keep, null = no room
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	patch := device.Patch{SetRoom: in.RoomID != nil}
	fields := map[string]string{}
	if in.Name != nil {
		patch.Name = new(strings.TrimSpace(*in.Name))
		checkName(fields, *patch.Name)
	}
	if patch.SetRoom && string(in.RoomID) != "null" {
		if err := json.Unmarshal(in.RoomID, &patch.RoomID); err != nil {
			fields["roomId"] = "Must be a room id or null."
		}
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	if in.Name == nil && !patch.SetRoom {
		writeError(w, http.StatusBadRequest, "invalid_input", "Send at least one field to change.")
		return
	}
	d, err := a.devices.UpdateDevice(r.Context(), r.PathValue("id"), patch)
	if errors.Is(err, device.ErrUnknownRoom) {
		writeFieldErrors(w, map[string]string{"roomId": "No such room."})
		return
	}
	d.Online = a.presence.Online(d.ID)
	writeResult(w, r, http.StatusOK, d, err)
}

// revokeDevice deletes the device and closes its live connection right away.
func (a *server) revokeDevice(w http.ResponseWriter, r *http.Request) {
	err := a.devices.RevokeDevice(r.Context(), r.PathValue("id"))
	if err == nil {
		a.presence.Disconnect(r.PathValue("id"))
	}
	writeResult(w, r, http.StatusNoContent, nil, err)
}

// writeResult writes v with status, 404 for device.ErrNotFound, or 500 for other errors.
func writeResult(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	switch {
	case errors.Is(err, device.ErrNotFound):
		writeNotFound(w)
	case err != nil:
		writeInternal(w, r, err)
	case status == http.StatusNoContent:
		w.WriteHeader(status)
	default:
		writeJSON(w, status, v)
	}
}

// checkName sets fields["name"] unless name has 1 to 80 characters (contract: Room, Device, Provider names).
func checkName(fields map[string]string, name string) {
	if n := utf8.RuneCountInString(name); n < 1 || n > 80 {
		fields["name"] = "Must be 1 to 80 characters."
	}
}
