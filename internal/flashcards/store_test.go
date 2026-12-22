package flashcards

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/db"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	s := NewStore(d)
	s.now = func() time.Time { return time.Date(2026, 12, 22, 21, 0, 0, 0, time.Local) }
	return s
}

func TestDecks(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if list, err := s.Decks(ctx); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("Decks = %#v, %v; want []", list, err)
	}
	spanish, err := s.CreateDeck(ctx, "Spanish")
	if err != nil || !strings.HasPrefix(spanish.ID, "deck_") || spanish.Name != "Spanish" || spanish.CardCount != 0 {
		t.Fatalf("CreateDeck = %+v, %v", spanish, err)
	}
	if _, err := s.CreateDeck(ctx, "SPANISH"); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("same name: err = %v", err)
	}
	capitals, _ := s.CreateDeck(ctx, "Capitals")
	if _, err := s.RenameDeck(ctx, capitals.ID, "spanish"); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("rename to a taken name: err = %v", err)
	}
	if d, err := s.RenameDeck(ctx, spanish.ID, "spanish"); err != nil || d.Name != "spanish" {
		t.Fatalf("rename to itself in another case = %+v, %v", d, err)
	}
	if _, err := s.RenameDeck(ctx, "deck_nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rename unknown: err = %v", err)
	}
	if list, _ := s.Decks(ctx); len(list) != 2 || list[0].ID != spanish.ID {
		t.Fatalf("Decks = %+v", list)
	}
}

// Counts: new = never asked, due = asked and due today or earlier (the server's local date).
func TestCardsAndCounts(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	d, _ := s.CreateDeck(ctx, "Spanish")
	fish, err := s.CreateCard(ctx, d.ID, "Fisch", "fish")
	if err != nil || !strings.HasPrefix(fish.ID, "card_") || fish.Due != nil || fish.IntervalDays != 0 || fish.Repetitions != 0 {
		t.Fatalf("CreateCard = %+v, %v", fish, err)
	}
	dog, _ := s.CreateCard(ctx, d.ID, "Hund", "dog")
	cat, _ := s.CreateCard(ctx, d.ID, "Katze", "cat")
	// Quiz progress comes with T25; set it directly here.
	for id, due := range map[string]string{dog.ID: "2026-12-22", cat.ID: "2026-12-23"} {
		if _, err := s.db.Exec("UPDATE card SET due = ?, interval_days = 1, repetitions = 1 WHERE id = ?", due, id); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Deck(ctx, d.ID)
	if err != nil || got.CardCount != 3 || got.NewCount != 1 || got.DueCount != 1 {
		t.Fatalf("Deck = %+v, %v; want 3 cards, 1 new, 1 due", got, err)
	}
	edited, err := s.UpdateCard(ctx, d.ID, dog.ID, nil, new("the dog"))
	if err != nil || edited.Front != "Hund" || edited.Back != "the dog" || edited.Due == nil || *edited.Due != "2026-12-22" || edited.Repetitions != 1 {
		t.Fatalf("UpdateCard keeps the progress: %+v, %v", edited, err)
	}
	if list, _ := s.Cards(ctx, d.ID); len(list) != 3 || list[0].ID != fish.ID {
		t.Fatalf("Cards = %+v", list)
	}
	other, _ := s.CreateDeck(ctx, "Other")
	if _, err := s.UpdateCard(ctx, other.ID, dog.ID, new("x"), nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("card through another deck: err = %v", err)
	}
	if err := s.DeleteCard(ctx, other.ID, dog.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete through another deck: err = %v", err)
	}
	if _, err := s.Cards(ctx, "deck_nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cards of an unknown deck: err = %v", err)
	}
	if err := s.DeleteCard(ctx, d.ID, dog.ID); err != nil {
		t.Fatal(err)
	}
	// Deleting the deck deletes its cards and their progress.
	if err := s.DeleteDeck(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	_ = s.db.QueryRow("SELECT count(*) FROM card").Scan(&left)
	if left != 0 {
		t.Fatalf("%d cards left after deleting the deck", left)
	}
	if err := s.DeleteDeck(ctx, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: err = %v", err)
	}
}

// Import skips exact duplicates (in the deck and in the file); the 5000-card limit is all or nothing.
func TestImport(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	d, _ := s.CreateDeck(ctx, "Spanish")
	_, _ = s.CreateCard(ctx, d.ID, "Fisch", "fish")
	added, skipped, err := s.Import(ctx, d.ID, []Card{{Front: "Fisch", Back: "fish"}, {Front: "Fisch", Back: "a fish"}, {Front: "Hund", Back: "dog"}, {Front: "Hund", Back: "dog"}})
	if err != nil || added != 2 || skipped != 2 {
		t.Fatalf("Import = %d added, %d skipped, %v", added, skipped, err)
	}
	many := make([]Card, MaxCards-2)
	for i := range many {
		many[i] = Card{Front: "w" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + time.Duration(i).String(), Back: "b"}
	}
	if _, _, err := s.Import(ctx, d.ID, many); !errors.Is(err, ErrDeckFull) {
		t.Fatalf("over the limit: err = %v", err)
	}
	if got, _ := s.Deck(ctx, d.ID); got.CardCount != 3 {
		t.Fatalf("a refused import stored cards: %d", got.CardCount)
	}
	if _, _, err := s.Import(ctx, "deck_nope", many[:1]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown deck: err = %v", err)
	}
}
