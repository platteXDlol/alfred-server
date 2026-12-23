package flashcards

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// MaxQuiz is the most cards in one quiz (due ones first, then new ones).
	MaxQuiz = 20
	// maxAsks is how often one card is asked in a quiz; a wrong card comes back until then.
	maxAsks = 3
)

var (
	// ErrNoQuiz means the device has no running quiz (none started, or it ended with the conversation).
	ErrNoQuiz = errors.New("no quiz is running")
	// ErrNoDecks means there is no deck at all.
	ErrNoDecks = errors.New("no decks")
	// ErrNothingDue means all cards of the deck are due later; Practise asks them anyway.
	ErrNothingDue = errors.New("nothing due")
	// ErrNothingToStudy means the deck has no cards.
	ErrNothingToStudy = errors.New("nothing to study")
)

// DeckChoiceError means no single deck matches the name; Names lists all decks.
type DeckChoiceError struct{ Names []string }

func (e *DeckChoiceError) Error() string { return "decks " + strings.Join(e.Names, ", ") }

// Status is the card the quiz asks now.
type Status struct {
	Deck   string
	Front  string
	Back   string
	Number int // 1-based position in the quiz
	Total  int // cards in the quiz, including wrong ones that come back

	Practice bool // the grades do not change the schedule
}

// Result is a graded card.
type Result struct {
	Back         string  // the right answer
	Next         *Status // nil: that was the last card
	Asked, Right int     // so far; Right counts cards right at the first ask
}

// quiz is one device's running quiz.
type quiz struct {
	deck     string
	practice bool
	queue    []string // card ids; queue[pos] is asked now
	pos      int
	asks     map[string]int
	current  Card
	asked    int
	right    int
	lastUsed time.Time
}

// Quizzes keeps the running quiz per device in memory; every grade is saved to the card at once,
// so a restart only loses the quiz itself.
type Quizzes struct {
	store *Store
	now   func() time.Time

	mu       sync.Mutex
	byDevice map[string]*quiz
}

// NewQuizzes returns quizzes over the store's decks.
func NewQuizzes(s *Store) *Quizzes {
	return &Quizzes{store: s, now: time.Now, byDevice: map[string]*quiz{}}
}

// running returns the device's quiz unless it was silent longer than idle; call with mu held.
func (q *Quizzes) running(device string, idle time.Duration) *quiz {
	z := q.byDevice[device]
	if z != nil && q.now().Sub(z.lastUsed) > idle {
		delete(q.byDevice, device)
		return nil
	}
	return z
}

func (z *quiz) status() *Status {
	return &Status{Deck: z.deck, Front: z.current.Front, Back: z.current.Back, Number: z.pos + 1, Total: len(z.queue), Practice: z.practice}
}

// Current returns the card the device's quiz asks now, or nil.
func (q *Quizzes) Current(device string, idle time.Duration) *Status {
	q.mu.Lock()
	defer q.mu.Unlock()
	if z := q.running(device, idle); z != nil {
		return z.status()
	}
	return nil
}

// Start begins a quiz on the deck named deckName (ignoring case and words like "the" and "deck"; a part of
// the name is enough when it fits one deck), replacing the device's running quiz.
func (q *Quizzes) Start(ctx context.Context, device, deckName string, idle time.Duration) (Status, error) {
	return q.start(ctx, device, deckName, false)
}

// Practise is Start that also works when nothing is due: it then asks the cards that are due next,
// without changing their schedule. With due cards it is a normal quiz, so no progress is lost.
func (q *Quizzes) Practise(ctx context.Context, device, deckName string, idle time.Duration) (Status, error) {
	return q.start(ctx, device, deckName, true)
}

func (q *Quizzes) start(ctx context.Context, device, deckName string, practise bool) (Status, error) {
	decks, err := q.store.Decks(ctx)
	if err != nil {
		return Status{}, err
	}
	d, err := matchDeck(decks, deckName)
	if err != nil {
		return Status{}, err
	}
	ids, err := q.cardIDs(ctx, d.ID, q.store.today())
	if err != nil {
		return Status{}, err
	}
	z := &quiz{deck: d.Name, queue: ids, pos: -1, asks: map[string]int{}}
	if len(ids) == 0 {
		if z.queue, err = q.cardIDs(ctx, d.ID, "9999-12-31"); err != nil {
			return Status{}, err
		}
		if len(z.queue) > 0 && !practise {
			return Status{}, ErrNothingDue
		}
		z.practice = true
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.byDevice, device)
	if err := q.advance(ctx, z); err != nil {
		return Status{}, err
	}
	if z.current.ID == "" {
		return Status{}, ErrNothingToStudy
	}
	q.byDevice[device] = z
	return *z.status(), nil
}

// cardIDs lists up to MaxQuiz cards due until the date: the soonest first, then the new ones.
func (q *Quizzes) cardIDs(ctx context.Context, deck, until string) ([]string, error) {
	rows, err := q.store.db.QueryContext(ctx, `SELECT id FROM card WHERE deck_id = ? AND (due IS NULL OR due <= ?)
		ORDER BY due IS NULL, due, created_at, rowid LIMIT ?`, deck, until, MaxQuiz)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// advance moves to the next card that still exists (one may be deleted meanwhile); none left
// leaves current empty. Call with mu held.
func (q *Quizzes) advance(ctx context.Context, z *quiz) error {
	z.current, z.lastUsed = Card{}, q.now()
	for z.pos+1 < len(z.queue) {
		z.pos++
		c, err := scanCard(q.store.db.QueryRowContext(ctx, cardColumns+" WHERE id = ?", z.queue[z.pos]))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		z.current = c
		z.asks[c.ID]++
		return nil
	}
	return nil
}

// Grade rates the current card, saves its SM-2 state and moves on. A wrong card comes back at the
// end of the quiz (at most maxAsks times) and is due tomorrow either way. Practice saves nothing.
func (q *Quizzes) Grade(ctx context.Context, device string, r Rating, idle time.Duration) (Result, error) {
	if _, ok := quality[r]; !ok {
		return Result{}, errors.New("rating must be again, hard, good or easy")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	z := q.running(device, idle)
	if z == nil {
		return Result{}, ErrNoQuiz
	}
	c := z.current
	var st state
	err := q.store.db.QueryRowContext(ctx, "SELECT repetitions, interval_days, ease FROM card WHERE id = ?", c.ID).Scan(&st.repetitions, &st.interval, &st.ease)
	if err != nil && !errors.Is(err, sql.ErrNoRows) { // a card deleted meanwhile is just skipped
		return Result{}, err
	}
	if err == nil && !z.practice {
		st = review(st, r)
		due := q.now().AddDate(0, 0, st.interval).Format(time.DateOnly)
		if _, err := q.store.db.ExecContext(ctx, "UPDATE card SET repetitions = ?, interval_days = ?, ease = ?, due = ? WHERE id = ?",
			st.repetitions, st.interval, st.ease, due, c.ID); err != nil {
			return Result{}, err
		}
	}
	first := z.asks[c.ID] == 1
	if first {
		z.asked++
	}
	if first && r != Again {
		z.right++
	}
	if r == Again && z.asks[c.ID] < maxAsks {
		z.queue = append(z.queue, c.ID)
	}
	if err := q.advance(ctx, z); err != nil {
		return Result{}, err
	}
	res := Result{Back: c.Back, Asked: z.asked, Right: z.right}
	if z.current.ID == "" {
		delete(q.byDevice, device)
	} else {
		res.Next = z.status()
	}
	return res, nil
}

// Stop ends the device's quiz; grades are already saved. ok is false without a running quiz.
func (q *Quizzes) Stop(device string) (asked, right int, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	z := q.byDevice[device]
	delete(q.byDevice, device)
	if z == nil {
		return 0, 0, false
	}
	return z.asked, z.right, true
}

// matchDeck finds the wanted deck: the same name, else the one deck containing it, else the only deck.
func matchDeck(decks []Deck, want string) (Deck, error) {
	if len(decks) == 0 {
		return Deck{}, ErrNoDecks
	}
	norm := func(s string) string {
		all := strings.Fields(strings.ToLower(s))
		words := slices.DeleteFunc(slices.Clone(all), func(w string) bool {
			return slices.Contains([]string{"the", "my", "deck", "flashcards", "cards"}, w)
		})
		if len(words) == 0 { // a deck may be called "My deck"
			words = all
		}
		return strings.Join(words, " ")
	}
	if i := slices.IndexFunc(decks, func(d Deck) bool { return strings.EqualFold(d.Name, strings.TrimSpace(want)) }); i >= 0 {
		return decks[i], nil
	}
	w := norm(want)
	if i := slices.IndexFunc(decks, func(d Deck) bool { return norm(d.Name) == w }); i >= 0 && w != "" {
		return decks[i], nil
	}
	var hits []Deck
	for _, d := range decks {
		if w != "" && strings.Contains(norm(d.Name), w) {
			hits = append(hits, d)
		}
	}
	switch {
	case len(hits) == 1:
		return hits[0], nil
	case len(decks) == 1 && w == "":
		return decks[0], nil
	}
	names := make([]string, len(decks))
	for i, d := range decks {
		names[i] = d.Name
	}
	return Deck{}, &DeckChoiceError{Names: names}
}
