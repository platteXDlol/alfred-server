package flashcards

import "math"

// Rating is how well the user knew a card; the full model derives it from the spoken answer.
type Rating string

const (
	Again Rating = "again" // wrong or no idea
	Hard  Rating = "hard"  // partly right
	Good  Rating = "good"  // right
	Easy  Rating = "easy"  // right, and the user says it was easy
)

// quality maps a rating to SM-2's 0–5 scale (below 3 = wrong).
var quality = map[Rating]float64{Again: 1, Hard: 3, Good: 4, Easy: 5}

// state is a card's SM-2 state.
type state struct {
	repetitions int // right answers in a row
	interval    int // days
	ease        float64
}

// review applies SM-2 (SuperMemo 2, Anki's ancestor). A wrong answer starts over with 1 day;
// right answers give 1, then 6 days, then the last interval times the ease. The ease is updated
// first, so a hard answer already shortens the next interval.
func review(st state, r Rating) state {
	q := quality[r]
	st.ease = math.Max(1.3, st.ease+0.1-(5-q)*(0.08+(5-q)*0.02))
	if q < 3 {
		st.repetitions, st.interval = 0, 1
		return st
	}
	st.repetitions++
	switch st.repetitions {
	case 1:
		st.interval = 1
	case 2:
		st.interval = 6
	default:
		st.interval = int(math.Round(float64(st.interval) * st.ease))
	}
	return st
}
