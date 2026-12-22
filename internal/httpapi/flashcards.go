package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/platteXDlol/alfred-server/internal/flashcards"
)

const (
	maxDeckName = 80
	maxImport   = 1 << 20 // contract: CSV up to 1 MB
)

// writeFlashcardsError answers the store's errors; ok is false when err was one.
func writeFlashcardsError(w http.ResponseWriter, r *http.Request, err error) (handled bool) {
	switch {
	case err == nil:
		return false
	case errors.Is(err, flashcards.ErrNotFound):
		writeNotFound(w)
	case errors.Is(err, flashcards.ErrNameTaken):
		writeJSON(w, http.StatusConflict, apiError{Code: "name_taken", Message: "A deck with this name already exists.",
			Fields: map[string]string{"name": "Choose another name."}})
	case errors.Is(err, flashcards.ErrDeckFull):
		writeError(w, http.StatusBadRequest, "deck_full", fmt.Sprintf("A deck holds at most %d cards.", flashcards.MaxCards))
	default:
		writeInternal(w, r, err)
	}
	return true
}

func (a *server) listDecks(w http.ResponseWriter, r *http.Request) {
	list, err := a.flashcards.Decks(r.Context())
	if !writeFlashcardsError(w, r, err) {
		writeJSON(w, http.StatusOK, list)
	}
}

// deckName reads and checks the DeckInput.
func deckName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var in struct{ Name string }
	if !decodeJSON(w, r, &in) {
		return "", false
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > maxDeckName {
		writeFieldErrors(w, map[string]string{"name": "Must be 1 to " + strconv.Itoa(maxDeckName) + " characters."})
		return "", false
	}
	return name, true
}

func (a *server) createDeck(w http.ResponseWriter, r *http.Request) {
	name, ok := deckName(w, r)
	if !ok {
		return
	}
	d, err := a.flashcards.CreateDeck(r.Context(), name)
	if !writeFlashcardsError(w, r, err) {
		writeJSON(w, http.StatusCreated, d)
	}
}

func (a *server) updateDeck(w http.ResponseWriter, r *http.Request) {
	name, ok := deckName(w, r)
	if !ok {
		return
	}
	d, err := a.flashcards.RenameDeck(r.Context(), r.PathValue("id"), name)
	if !writeFlashcardsError(w, r, err) {
		writeJSON(w, http.StatusOK, d)
	}
}

func (a *server) deleteDeck(w http.ResponseWriter, r *http.Request) {
	if !writeFlashcardsError(w, r, a.flashcards.DeleteDeck(r.Context(), r.PathValue("id"))) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *server) listCards(w http.ResponseWriter, r *http.Request) {
	list, err := a.flashcards.Cards(r.Context(), r.PathValue("id"))
	if !writeFlashcardsError(w, r, err) {
		writeJSON(w, http.StatusOK, list)
	}
}

// cardSides reads front and back (trimmed); create needs both, a patch at least one.
func cardSides(w http.ResponseWriter, r *http.Request, create bool) (front, back *string, ok bool) {
	var in struct{ Front, Back *string }
	if !decodeJSON(w, r, &in) {
		return nil, nil, false
	}
	if !create && in.Front == nil && in.Back == nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "Send at least one field to change.")
		return nil, nil, false
	}
	fields := map[string]string{}
	for key, side := range map[string]*string{"front": in.Front, "back": in.Back} {
		if side == nil && !create {
			continue
		}
		if side != nil {
			*side = strings.TrimSpace(*side)
		}
		if side == nil || *side == "" || utf8.RuneCountInString(*side) > flashcards.MaxSide {
			fields[key] = "Must be 1 to " + strconv.Itoa(flashcards.MaxSide) + " characters."
		}
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return nil, nil, false
	}
	return in.Front, in.Back, true
}

func (a *server) createCard(w http.ResponseWriter, r *http.Request) {
	front, back, ok := cardSides(w, r, true)
	if !ok {
		return
	}
	c, err := a.flashcards.CreateCard(r.Context(), r.PathValue("id"), *front, *back)
	if !writeFlashcardsError(w, r, err) {
		writeJSON(w, http.StatusCreated, c)
	}
}

func (a *server) updateCard(w http.ResponseWriter, r *http.Request) {
	front, back, ok := cardSides(w, r, false)
	if !ok {
		return
	}
	c, err := a.flashcards.UpdateCard(r.Context(), r.PathValue("id"), r.PathValue("cardId"), front, back)
	if !writeFlashcardsError(w, r, err) {
		writeJSON(w, http.StatusOK, c)
	}
}

func (a *server) deleteCard(w http.ResponseWriter, r *http.Request) {
	if !writeFlashcardsError(w, r, a.flashcards.DeleteCard(r.Context(), r.PathValue("id"), r.PathValue("cardId"))) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *server) importCards(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, maxImport+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "Could not read the file.")
		return
	}
	if len(data) > maxImport {
		msg := "The file is larger than 1 MB."
		if r.ContentLength > maxImport {
			msg = fmt.Sprintf("The file is %.1f MB; the limit is 1 MB.", float64(r.ContentLength)/(1<<20))
		}
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", msg)
		return
	}
	// The deck first: a CSV error for a deck that does not exist would be misleading.
	if _, err := a.flashcards.Deck(r.Context(), r.PathValue("id")); writeFlashcardsError(w, r, err) {
		return
	}
	cards, err := flashcards.ParseCSV(data)
	if le, ok := errors.AsType[*flashcards.LineError](err); ok {
		writeJSON(w, http.StatusBadRequest, apiError{Code: "invalid_csv", Message: "Some fields are invalid.", Fields: map[string]string{"csv": le.Error()}})
		return
	}
	if writeFlashcardsError(w, r, err) {
		return
	}
	added, skipped, err := a.flashcards.Import(r.Context(), r.PathValue("id"), cards)
	if !writeFlashcardsError(w, r, err) {
		writeJSON(w, http.StatusOK, map[string]int{"added": added, "skipped": skipped})
	}
}
