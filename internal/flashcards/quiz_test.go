package flashcards

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

const dev = "dev_kitchen"

// quizWorld: a deck with one due card (asked yesterday), one card due tomorrow and two new ones.
func quizWorld(t *testing.T) (*Store, *Quizzes, *time.Time, string) {
	t.Helper()
	s := newStore(t)
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.Local)
	s.now = func() time.Time { return now }
	ctx := context.Background()
	d, _ := s.CreateDeck(ctx, "Spanish")
	for _, c := range [][3]string{{"Hund", "dog", "new"}, {"Fisch", "fish", "2026-12-22"}, {"Katze", "cat", "2026-12-23"}, {"Maus", "mouse", "new"}} {
		card, err := s.CreateCard(ctx, d.ID, c[0], c[1])
		if err != nil {
			t.Fatal(err)
		}
		if c[2] != "new" {
			if _, err := s.db.Exec("UPDATE card SET due = ?, repetitions = 1, interval_days = 1 WHERE id = ?", c[2], card.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	q := NewQuizzes(s)
	q.now = s.now
	return s, q, &now, d.ID
}

func fronts(t *testing.T, q *Quizzes, grades ...Rating) string {
	t.Helper()
	cur := q.Current(dev, time.Hour)
	got := ""
	for _, g := range grades {
		if cur == nil {
			t.Fatalf("no card left after %q", got)
		}
		got += cur.Front + " "
		res, err := q.Grade(context.Background(), dev, g, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		cur = res.Next
	}
	if cur != nil {
		t.Fatalf("quiz still has %q after %q", cur.Front, got)
	}
	return got
}

// Due cards first, then new ones; a card due tomorrow is not asked. A wrong card comes back at the end.
func TestQuizOrderAndAgain(t *testing.T) {
	_, q, _, _ := quizWorld(t)
	st, err := q.Start(context.Background(), dev, " spanish deck ", time.Hour)
	if err != nil || st.Deck != "Spanish" || st.Front != "Fisch" || st.Back != "fish" || st.Number != 1 || st.Total != 3 {
		t.Fatalf("Start = %+v, %v", st, err)
	}
	if got := fronts(t, q, Good, Again, Good, Good); got != "Fisch Hund Maus Hund " {
		t.Fatalf("order = %q", got)
	}
	if q.Current(dev, time.Hour) != nil {
		t.Fatal("the quiz is still running after the last card")
	}
}

// Grades are saved at once: "again" is due tomorrow with interval 1; SM-2 over two days gives 1, then 6.
func TestQuizSavesProgress(t *testing.T) {
	s, q, now, deck := quizWorld(t)
	ctx := context.Background()
	card := func(front string) Card {
		list, _ := s.Cards(ctx, deck)
		for _, c := range list {
			if c.Front == front {
				return c
			}
		}
		t.Fatalf("no card %q", front)
		return Card{}
	}
	if _, err := q.Start(ctx, dev, "Spanish", time.Hour); err != nil {
		t.Fatal(err)
	}
	fronts(t, q, Again, Good, Good, Good) // Fisch wrong, Hund, Maus, Fisch again
	if c := card("Hund"); c.IntervalDays != 1 || c.Repetitions != 1 || *c.Due != "2026-12-23" {
		t.Fatalf("Hund after good = %+v", c)
	}
	if c := card("Fisch"); c.IntervalDays != 1 || c.Repetitions != 1 || *c.Due != "2026-12-23" {
		t.Fatalf("Fisch after again, then good = %+v", c)
	}
	*now = now.AddDate(0, 0, 1)
	if _, err := q.Start(ctx, dev, "Spanish", time.Hour); err != nil {
		t.Fatal(err)
	}
	fronts(t, q, Good, Good, Good, Good) // Hund, Fisch, Katze, Maus: all due today
	if c := card("Hund"); c.IntervalDays != 6 || c.Repetitions != 2 || *c.Due != "2026-12-29" {
		t.Fatalf("Hund after a second good on the next day = %+v", c)
	}
}

// Stop keeps what was graded; silence longer than the conversation window ends the quiz.
func TestQuizStopAndIdle(t *testing.T) {
	s, q, now, deck := quizWorld(t)
	ctx := context.Background()
	_, _ = q.Start(ctx, dev, "Spanish", 15*time.Minute)
	if _, err := q.Grade(ctx, dev, Good, 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	if asked, right, ok := q.Stop(dev); !ok || asked != 1 || right != 1 {
		t.Fatalf("Stop = %d, %d, %v", asked, right, ok)
	}
	if d, _ := s.Deck(ctx, deck); d.DueCount != 0 {
		t.Fatalf("the graded card is still due: %+v", d)
	}
	if _, _, ok := q.Stop(dev); ok {
		t.Fatal("Stop without a quiz reported one")
	}
	_, _ = q.Start(ctx, dev, "Spanish", 15*time.Minute)
	*now = now.Add(14 * time.Minute)
	if q.Current(dev, 15*time.Minute) == nil {
		t.Fatal("the quiz ended before the window")
	}
	*now = now.Add(16 * time.Minute)
	if q.Current(dev, 15*time.Minute) != nil {
		t.Fatal("the quiz outlived the conversation window")
	}
	if _, err := q.Grade(ctx, dev, Good, 15*time.Minute); !errors.Is(err, ErrNoQuiz) {
		t.Fatalf("grade after the window: err = %v", err)
	}
	if q.Current("dev_other", time.Hour) != nil {
		t.Fatal("another device sees the quiz")
	}
}

// A wrong card comes back at most 3 times per quiz, so the quiz always ends.
func TestQuizAgainHasALimit(t *testing.T) {
	s, q, _, _ := quizWorld(t)
	ctx := context.Background()
	d, _ := s.CreateDeck(ctx, "One")
	_, _ = s.CreateCard(ctx, d.ID, "Baum", "tree")
	_, _ = q.Start(ctx, dev, "One", time.Hour)
	if got := fronts(t, q, Again, Again, Again); got != "Baum Baum Baum " {
		t.Fatalf("asked = %q", got)
	}
}

// At most 20 cards per quiz.
func TestQuizLimit(t *testing.T) {
	s, q, _, _ := quizWorld(t)
	ctx := context.Background()
	d, _ := s.CreateDeck(ctx, "Big")
	for i := range 30 {
		_, _ = s.CreateCard(ctx, d.ID, fmt.Sprint("front ", i), "back")
	}
	if st, err := q.Start(ctx, dev, "big", time.Hour); err != nil || st.Total != MaxQuiz {
		t.Fatalf("Start = %+v, %v; want %d cards", st, err, MaxQuiz)
	}
}

func TestQuizStartProblems(t *testing.T) {
	s, q, _, _ := quizWorld(t)
	ctx := context.Background()
	_, _ = s.CreateDeck(ctx, "Spanish verbs")
	_, _ = s.CreateDeck(ctx, "Capitals") // empty
	for want, wantErr := range map[string]string{
		"French":   "decks Spanish, Spanish verbs, Capitals",
		"":         "decks Spanish, Spanish verbs, Capitals",
		"Capitals": "nothing to study",
	} {
		_, err := q.Start(ctx, dev, want, time.Hour)
		if err == nil || err.Error() != wantErr {
			t.Errorf("Start(%q) err = %v, want %q", want, err, wantErr)
		}
	}
	// A part of the name is enough when it matches one deck.
	if st, err := q.Start(ctx, dev, "verbs", time.Hour); !errors.Is(err, ErrNothingToStudy) && (err != nil || st.Deck != "Spanish verbs") {
		t.Fatalf("Start(verbs) = %+v, %v", st, err)
	}
	// T34: spoken forms of the same name.
	for _, name := range []string{"deck Spanish", "the deck Spanish", "my Spanish deck", "Spanish flashcards", "The Spanish Deck"} {
		if st, err := q.Start(ctx, dev, name, time.Hour); err != nil || st.Deck != "Spanish" {
			t.Errorf("Start(%q) = %+v, %v", name, st, err)
		}
	}
	// The exact name wins over a shortened one.
	_, _ = s.CreateDeck(ctx, "My Spanish")
	if _, err := q.Start(ctx, dev, "my spanish", time.Hour); !errors.Is(err, ErrNothingToStudy) {
		t.Errorf("Start(my spanish) err = %v, want the empty deck of that name", err)
	}
	// A deck whose name is only such words can still be found.
	_, _ = s.CreateDeck(ctx, "My deck")
	if _, err := q.Start(ctx, dev, "my deck", time.Hour); !errors.Is(err, ErrNothingToStudy) {
		t.Errorf("Start(my deck) err = %v, want the empty deck", err)
	}
	empty := NewQuizzes(newStore(t))
	if _, err := empty.Start(ctx, dev, "Spanish", time.Hour); !errors.Is(err, ErrNoDecks) {
		t.Fatalf("no decks: err = %v", err)
	}
}

// T35: with nothing due the user can practise anyway: the soonest cards first, and the schedule
// stays as it is. With due cards it is a normal quiz, so no progress is lost.
func TestQuizPractise(t *testing.T) {
	s, q, _, deck := quizWorld(t)
	ctx := context.Background()
	if st, err := q.Practise(ctx, dev, "Spanish", time.Hour); err != nil || st.Practice || st.Total != 3 {
		t.Fatalf("with due cards = %+v, %v; want a normal quiz of 3", st, err)
	}
	fronts(t, q, Good, Good, Good)

	if _, err := q.Start(ctx, dev, "Spanish", time.Hour); !errors.Is(err, ErrNothingDue) {
		t.Fatalf("Start err = %v, want ErrNothingDue", err)
	}
	if _, err := s.db.Exec("UPDATE card SET due = '2026-12-30' WHERE front = 'Hund'"); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Cards(ctx, deck)
	st, err := q.Practise(ctx, dev, "Spanish", time.Hour)
	if err != nil || !st.Practice || st.Total != 4 {
		t.Fatalf("Practise = %+v, %v; want practice with all 4 cards", st, err)
	}
	// A wrong card still comes back in the same round.
	if got := fronts(t, q, Again, Good, Good, Good, Good); !strings.HasSuffix(got, "Hund "+strings.Fields(got)[0]+" ") {
		t.Errorf("order = %s; want Hund (due last) and then the wrong card again", got)
	}
	after, _ := s.Cards(ctx, deck)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("practice changed the schedule:\n%+v\n%+v", before, after)
	}

	_, _ = s.CreateDeck(ctx, "Capitals")
	if _, err := q.Practise(ctx, dev, "Capitals", time.Hour); !errors.Is(err, ErrNothingToStudy) {
		t.Errorf("empty deck err = %v", err)
	}
}
