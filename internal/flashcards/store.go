// Package flashcards stores decks and cards with their SM-2 state (contract: /decks).
package flashcards

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/platteXDlol/alfred-server/internal/id"
)

// MaxCards is the most cards a deck holds (contract).
const MaxCards = 5000

var (
	// ErrNotFound means there is no such deck, or no such card in the deck.
	ErrNotFound = errors.New("not found")
	// ErrNameTaken means another deck has the name, ignoring case.
	ErrNameTaken = errors.New("deck name taken")
	// ErrDeckFull means the deck would have more than MaxCards cards; nothing was stored.
	ErrDeckFull = errors.New("deck full")
)

// Deck is a deck with its card counts (contract: Deck).
type Deck struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CardCount int       `json:"cardCount"`
	DueCount  int       `json:"dueCount"` // asked before and due today or earlier
	NewCount  int       `json:"newCount"` // never asked
	CreatedAt time.Time `json:"createdAt"`
}

// Card is a card with its SM-2 state (contract: Card).
type Card struct {
	ID           string  `json:"id"`
	Front        string  `json:"front"`
	Back         string  `json:"back"`
	Due          *string `json:"due"` // local date YYYY-MM-DD; nil = new
	IntervalDays int     `json:"intervalDays"`
	Repetitions  int     `json:"repetitions"`
}

// Store keeps decks and cards.
type Store struct {
	db  *sql.DB
	now func() time.Time // the local date decides what is due
}

// NewStore returns a Store.
func NewStore(d *sql.DB) *Store { return &Store{db: d, now: time.Now} }

func (s *Store) today() string { return s.now().Format(time.DateOnly) }

const deckColumns = `SELECT d.id, d.name, d.created_at,
	(SELECT count(*) FROM card c WHERE c.deck_id = d.id),
	(SELECT count(*) FROM card c WHERE c.deck_id = d.id AND c.due <= ?),
	(SELECT count(*) FROM card c WHERE c.deck_id = d.id AND c.due IS NULL)
	FROM deck d`

func scanDeck(row interface{ Scan(...any) error }) (Deck, error) {
	var d Deck
	var created string
	if err := row.Scan(&d.ID, &d.Name, &created, &d.CardCount, &d.DueCount, &d.NewCount); err != nil {
		return Deck{}, err
	}
	var err error
	d.CreatedAt, err = time.Parse(time.RFC3339, created)
	return d, err
}

// Decks returns all decks, oldest first.
func (s *Store) Decks(ctx context.Context) ([]Deck, error) {
	rows, err := s.db.QueryContext(ctx, deckColumns+" ORDER BY d.created_at, d.rowid", s.today())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []Deck{}
	for rows.Next() {
		d, err := scanDeck(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

// Deck returns one deck or ErrNotFound.
func (s *Store) Deck(ctx context.Context, deckID string) (Deck, error) {
	d, err := scanDeck(s.db.QueryRowContext(ctx, deckColumns+" WHERE d.id = ?", s.today(), deckID))
	if errors.Is(err, sql.ErrNoRows) {
		return Deck{}, ErrNotFound
	}
	return d, err
}

// nameTaken checks for another deck with the name; the unique index is the backstop.
func nameTaken(ctx context.Context, tx *sql.Tx, name, deckID string) error {
	var taken bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM deck WHERE name = ? COLLATE NOCASE AND id <> ?)", name, deckID).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return ErrNameTaken
	}
	return nil
}

// CreateDeck adds an empty deck.
func (s *Store) CreateDeck(ctx context.Context, name string) (Deck, error) {
	d := Deck{ID: id.New("deck"), Name: name, CreatedAt: time.Now().UTC().Truncate(time.Second)}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := nameTaken(ctx, tx, name, d.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO deck (id, name, created_at) VALUES (?, ?, ?)", d.ID, d.Name, d.CreatedAt.Format(time.RFC3339))
		return err
	})
	return d, err
}

// RenameDeck changes the name.
func (s *Store) RenameDeck(ctx context.Context, deckID, name string) (Deck, error) {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := nameTaken(ctx, tx, name, deckID); err != nil {
			return err
		}
		return affected(tx.ExecContext(ctx, "UPDATE deck SET name = ? WHERE id = ?", name, deckID))
	})
	if err != nil {
		return Deck{}, err
	}
	return s.Deck(ctx, deckID)
}

// DeleteDeck removes the deck with its cards and their progress (ON DELETE CASCADE).
func (s *Store) DeleteDeck(ctx context.Context, deckID string) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM deck WHERE id = ?", deckID))
}

const cardColumns = "SELECT id, front, back, due, interval_days, repetitions FROM card"

func scanCard(row interface{ Scan(...any) error }) (Card, error) {
	var c Card
	err := row.Scan(&c.ID, &c.Front, &c.Back, &c.Due, &c.IntervalDays, &c.Repetitions)
	return c, err
}

// Cards returns the cards of a deck, oldest first, or ErrNotFound for an unknown deck.
func (s *Store) Cards(ctx context.Context, deckID string) ([]Card, error) {
	if _, err := s.Deck(ctx, deckID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, cardColumns+" WHERE deck_id = ? ORDER BY created_at, rowid", deckID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []Card{}
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// CreateCard adds a new card (never asked).
func (s *Store) CreateCard(ctx context.Context, deckID, front, back string) (Card, error) {
	c := Card{ID: id.New("card"), Front: front, Back: back}
	err := s.inTx(ctx, func(tx *sql.Tx) error { return insert(ctx, tx, deckID, []Card{c}) })
	return c, err
}

// UpdateCard changes the front and/or back; nil keeps a side. The quiz progress stays.
func (s *Store) UpdateCard(ctx context.Context, deckID, cardID string, front, back *string) (Card, error) {
	c, err := scanCard(s.db.QueryRowContext(ctx, `UPDATE card SET front = coalesce(?, front), back = coalesce(?, back)
		WHERE id = ? AND deck_id = ? RETURNING id, front, back, due, interval_days, repetitions`, front, back, cardID, deckID))
	if errors.Is(err, sql.ErrNoRows) {
		return Card{}, ErrNotFound
	}
	return c, err
}

// DeleteCard removes a card of the deck.
func (s *Store) DeleteCard(ctx context.Context, deckID, cardID string) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM card WHERE id = ? AND deck_id = ?", cardID, deckID))
}

// Import adds the cards, skipping exact duplicates (same front and back) of the deck and of the
// file. All or nothing: over MaxCards stores none.
func (s *Store) Import(ctx context.Context, deckID string, cards []Card) (added, skipped int, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT front, back FROM card WHERE deck_id = ?", deckID)
		if err != nil {
			return err
		}
		seen := map[[2]string]bool{}
		for rows.Next() {
			var k [2]string
			if err := rows.Scan(&k[0], &k[1]); err != nil {
				_ = rows.Close()
				return err
			}
			seen[k] = true
		}
		if err := rows.Close(); err != nil {
			return err
		}
		var fresh []Card
		for _, c := range cards {
			if k := [2]string{c.Front, c.Back}; !seen[k] {
				seen[k] = true
				c.ID = id.New("card")
				fresh = append(fresh, c)
			}
		}
		added, skipped = len(fresh), len(cards)-len(fresh)
		return insert(ctx, tx, deckID, fresh)
	})
	if err != nil {
		return 0, 0, err
	}
	return added, skipped, nil
}

// insert adds cards to the deck within tx, keeping the deck at most MaxCards.
func insert(ctx context.Context, tx *sql.Tx, deckID string, cards []Card) error {
	var exists bool
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM deck WHERE id = ?), (SELECT count(*) FROM card WHERE deck_id = ?)", deckID, deckID).Scan(&exists, &count); err != nil {
		return err
	}
	switch {
	case !exists:
		return ErrNotFound
	case count+len(cards) > MaxCards:
		return ErrDeckFull
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO card (id, deck_id, front, back, created_at) VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	created := time.Now().UTC().Format(time.RFC3339)
	for _, c := range cards {
		if _, err := stmt.ExecContext(ctx, c.ID, deckID, c.Front, c.Back, created); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) inTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// affected turns "no row changed" into ErrNotFound.
func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
