package flashcards

import (
	"math"
	"testing"
)

// SM-2 like Anki's ancestor: right answers grow the interval 1, 6, then × ease; wrong resets it to 1 day.
func TestReview(t *testing.T) {
	st := state{ease: 2.5}
	var intervals []int
	for _, r := range []Rating{Good, Good, Good} {
		st = review(st, r)
		intervals = append(intervals, st.interval)
	}
	if intervals[0] != 1 || intervals[1] != 6 || intervals[2] != 15 || st.repetitions != 3 || st.ease != 2.5 {
		t.Fatalf("good ×3: intervals %v, state %+v; want 1, 6, 15 with ease 2.5", intervals, st)
	}
	st = review(st, Again)
	if st.interval != 1 || st.repetitions != 0 || math.Abs(st.ease-1.96) > 1e-9 {
		t.Fatalf("again: %+v; want interval 1, repetitions 0, ease 1.96", st)
	}
	if st := review(state{ease: 2.5}, Easy); st.interval != 1 || math.Abs(st.ease-2.6) > 1e-9 {
		t.Fatalf("easy: %+v", st)
	}
	if st := review(state{ease: 2.5, repetitions: 2, interval: 6}, Hard); st.interval != 14 || math.Abs(st.ease-2.36) > 1e-9 {
		t.Fatalf("hard: %+v; want interval round(6 × 2.36) = 14", st)
	}
	// The ease never drops below 1.3, however often a card is wrong.
	st = state{ease: 1.4}
	for range 5 {
		st = review(st, Again)
	}
	if st.ease != 1.3 {
		t.Fatalf("ease after many wrong answers = %v, want 1.3", st.ease)
	}
}
