package configured

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/turn"
)

// quizDeck: deck "Spanish" with two new cards.
func quizDeck(t *testing.T, w *world) string {
	t.Helper()
	ctx := context.Background()
	d, err := w.cards.CreateDeck(ctx, "Spanish")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"Fisch", "fish"}, {"Hund", "dog"}} {
		if _, err := w.cards.CreateCard(ctx, d.ID, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
	}
	return d.ID
}

// quizTurn runs one turn in which the full model calls the quiz tool call ("name args");
// haURL "" = no Home Assistant.
func quizTurn(t *testing.T, w *world, call, haURL string) *sink {
	t.Helper()
	w.llmQuiz, w.llmRequests = call, nil
	m, err := w.load(t, complete(), haURL)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := runTurn(t, m)
	if err != nil || s.text.String() != "From the model." || s.path != turn.PathFullModel {
		t.Fatalf("err %v, text %q, path %s", err, s.text.String(), s.path)
	}
	return s
}

// T25: "Quiz me on Spanish" asks the first card, without giving its answer away.
func TestQuizStarts(t *testing.T) {
	w := newWorld(t, haNoHit)
	quizDeck(t, w)
	quizTurn(t, w, `quiz_start {"deck":"spanish"}`, "")
	if len(w.llmRequests) != 2 || !strings.HasPrefix(w.llmRequests[0], "tools 5: ") {
		t.Fatalf("requests %q", w.llmRequests)
	}
	answer := w.llmRequests[1]
	if !strings.Contains(answer, `"Fisch"`) || strings.Contains(answer, `"fish"`) || !strings.Contains(answer, "Spanish") {
		t.Errorf("answer request should ask Fisch without its answer: %s", answer)
	}
	// T27: "do not say it" made the model hide the card itself, so the user never heard the question.
	if !strings.Contains(answer, "Read this card to the user") || strings.Contains(answer, "do not say it") {
		t.Errorf("answer request must tell the model to read the card aloud: %s", answer)
	}
	if st := w.quiz.Current(testDevice, time.Hour); st == nil || st.Front != "Fisch" {
		t.Fatalf("running quiz = %+v", st)
	}
}

// During a quiz the answer goes straight to the full model (not to Home Assistant), which sees the
// card with its right answer and can grade it; the grade is saved and the next card is asked.
func TestQuizAnswerIsGraded(t *testing.T) {
	w := newWorld(t, haDone) // HA would handle anything – it must not be asked
	deck := quizDeck(t, w)
	if _, err := w.quiz.Start(context.Background(), testDevice, "Spanish", 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	quizTurn(t, w, `quiz_grade {"rating":"good"}`, w.srv.URL+"/ha")
	if w.haLanguage != "" {
		t.Error("Home Assistant was asked during the quiz")
	}
	if !strings.HasPrefix(w.llmRequests[0], "tools 8: ") {
		t.Errorf("first request = %q; want quiz_grade, quiz_stop and home_state offered too", w.llmRequests[0])
	}
	for _, want := range []string{`"Fisch"`, `"fish"`, "quiz_grade", "leniently", "what speech recognition understood"} {
		if !strings.Contains(w.llmSystem, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	if answer := w.llmRequests[1]; !strings.Contains(answer, `right answer was "fish"`) || !strings.Contains(answer, `"Hund"`) ||
		!strings.Contains(answer, "Read this card to the user") {
		t.Errorf("answer request = %s", answer)
	}
	cards, _ := w.cards.Cards(context.Background(), deck)
	if cards[0].Repetitions != 1 || cards[0].Due == nil {
		t.Errorf("the grade was not saved: %+v", cards[0])
	}
	// The last card ends the quiz.
	quizTurn(t, w, `quiz_grade {"rating":"again"}`, "")
	quizTurn(t, w, `quiz_grade {"rating":"good"}`, "")
	if answer := w.llmRequests[1]; !strings.Contains(answer, "last card") || !strings.Contains(answer, "2 answered, 1 right") {
		t.Errorf("last answer request = %s", answer)
	}
	if w.quiz.Current(testDevice, time.Hour) != nil {
		t.Error("the quiz is still running")
	}
}

// "Stop the quiz" ends it; the progress so far is kept.
func TestQuizStops(t *testing.T) {
	w := newWorld(t, haNoHit)
	quizDeck(t, w)
	if _, err := w.quiz.Start(context.Background(), testDevice, "Spanish", 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	quizTurn(t, w, `quiz_stop {}`, "")
	if w.quiz.Current(testDevice, time.Hour) != nil || !strings.Contains(w.llmRequests[1], "stopped") {
		t.Fatalf("quiz %+v, answer request %s", w.quiz.Current(testDevice, time.Hour), w.llmRequests[1])
	}
}

// The model learns what went wrong: unknown deck (with the list), no decks, a bad rating, no quiz.
func TestQuizProblems(t *testing.T) {
	for name, tc := range map[string]struct {
		call, want string
		deck, run  bool
	}{
		"unknown deck": {`quiz_start {"deck":"French"}`, "The decks are: Spanish", true, false},
		"no decks":     {`quiz_start {"deck":"French"}`, "Flashcards page", false, false},
		"bad rating":   {`quiz_grade {"rating":"great"}`, "again, hard, good or easy", true, true},
		"no quiz":      {`quiz_stop {}`, "No quiz is running", true, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, haNoHit)
			if tc.deck {
				quizDeck(t, w)
			}
			if tc.run {
				if _, err := w.quiz.Start(context.Background(), testDevice, "Spanish", 15*time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			quizTurn(t, w, tc.call, "")
			if !strings.Contains(w.llmRequests[1], tc.want) {
				t.Errorf("answer request lacks %q: %s", tc.want, w.llmRequests[1])
			}
		})
	}
}

// T35: nothing due → Alfred offers practice; when the user agrees, the quiz runs without saving.
func TestQuizOffersPractice(t *testing.T) {
	w := newWorld(t, haNoHit)
	deck := quizDeck(t, w)
	ctx := context.Background()
	if _, err := w.quiz.Start(ctx, testDevice, "Spanish", time.Hour); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := w.quiz.Grade(ctx, testDevice, "good", time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := w.cards.Cards(ctx, deck)

	quizTurn(t, w, `quiz_start {"deck":"Spanish"}`, "")
	if a := w.llmRequests[1]; !strings.Contains(a, "Offer to practise anyway") || w.quiz.Current(testDevice, time.Hour) != nil {
		t.Fatalf("answer request = %s", a)
	}
	quizTurn(t, w, `quiz_start {"deck":"Spanish","practise":true}`, "")
	if a := w.llmRequests[1]; !strings.Contains(a, "practice") || !strings.Contains(a, `"Fisch"`) {
		t.Fatalf("answer request = %s", a)
	}
	quizTurn(t, w, `quiz_grade {"rating":"again"}`, "")
	if after, _ := w.cards.Cards(ctx, deck); !reflect.DeepEqual(before, after) {
		t.Errorf("practice changed the schedule: %+v", after)
	}
}
