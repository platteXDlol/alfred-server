package configured

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/platteXDlol/alfred-server/internal/flashcards"
	"github.com/platteXDlol/alfred-server/internal/llm"
)

var (
	quizStartTool = llm.Tool{
		Name:        "quiz_start",
		Description: "Start a flashcard quiz on one of the user's decks (\"Quiz me on Spanish\").",
		Schema:      json.RawMessage(`{"type":"object","properties":{"deck":{"type":"string","description":"Name of the deck"},"practise":{"type":"boolean","description":"true only after the user agreed to practise cards that are not due yet"}},"required":["deck"]}`),
	}
	quizGradeTool = llm.Tool{
		Name:        "quiz_grade",
		Description: "Grade the user's answer to the current flashcard and get the next card.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"rating":{"type":"string","enum":["again","hard","good","easy"]}},"required":["rating"]}`),
	}
	quizStopTool = llm.Tool{
		Name:        "quiz_stop",
		Description: "End the running flashcard quiz when the user wants to stop.",
		Schema:      json.RawMessage(`{"type":"object","properties":{}}`),
	}
)

// quizPrompt tells the full model the card it asked, because the conversation history keeps only
// what was said, not the tool results with the right answer.
func quizPrompt(st *flashcards.Status) string {
	return fmt.Sprintf("\n\nA flashcard quiz is running (deck %q, card %d of %d). You asked the user for the answer to %q. "+
		"The right answer is %q. When the user answers, judge leniently: synonyms, a missing article, small slips "+
		"and a different word order count as right. "+
		"You read what speech recognition understood, which often writes a foreign word as a similar sounding one of another "+
		"language (\"Hoont\" or \"hunt\" for \"Hund\"): when it could sound like the right answer, it is right. "+
		"Then call quiz_grade with again (wrong or no idea), hard (partly right), "+
		"good (right) or easy (right, and the user says it was easy). Do not say the right answer before grading. "+
		"If the user wants to end the quiz, call quiz_stop.", st.Deck, st.Number, st.Total, st.Front, st.Back)
}

// quizTools are offered to the full model: start always, grade and stop only during a quiz.
func (m *Models) quizTools() []llm.Tool {
	switch {
	case m.quiz == nil:
		return nil
	case m.quizNow != nil:
		return []llm.Tool{quizStartTool, quizGradeTool, quizStopTool}
	default:
		return []llm.Tool{quizStartTool}
	}
}

// askCard names what to say and what not: "do not say it" alone made the model hide the card (T27).
func askCard(st *flashcards.Status) string {
	return fmt.Sprintf("Card %d of %d: %q. Read this card to the user and ask for its answer; never say the answer.", st.Number, st.Total, st.Front)
}

// quizCall runs a quiz tool and writes the result for the answer to b.
func (m *Models) quizCall(ctx context.Context, c llm.ToolCall, b *strings.Builder) {
	b.WriteString("\nYou used " + c.Name + ": ")
	var args struct {
		Deck, Rating string
		Practise     bool
	}
	_ = json.Unmarshal(c.Args, &args) // bad arguments end up as an unknown deck or rating below
	switch c.Name {
	case quizStartTool.Name:
		start := m.quiz.Start
		if args.Practise {
			start = m.quiz.Practise
		}
		st, err := start(ctx, m.deviceID, args.Deck, m.idle)
		choice, isChoice := errors.AsType[*flashcards.DeckChoiceError](err)
		switch {
		case isChoice:
			fmt.Fprintf(b, "no deck matches %q. The decks are: %s. Ask the user which one.\n", args.Deck, strings.Join(choice.Names, ", "))
		case errors.Is(err, flashcards.ErrNoDecks):
			b.WriteString("there are no flashcard decks yet. Tell the user to create one on the Flashcards page of the dashboard.\n")
		case errors.Is(err, flashcards.ErrNothingToStudy):
			b.WriteString("this deck has no cards yet. Tell the user to add some on the Flashcards page of the dashboard.\n")
		case errors.Is(err, flashcards.ErrNothingDue):
			b.WriteString("the quiz did not start: no card of this deck is due today. Offer to practise anyway, without changing the schedule. " +
				"If the user agrees, call quiz_start again with practise true.\n")
		case err != nil:
			fmt.Fprintf(b, "the quiz could not start (%s). Tell the user briefly.\n", err)
		default:
			if st.Practice {
				b.WriteString("this is practice, the schedule does not change; ")
			}
			fmt.Fprintf(b, "the quiz on deck %q started with %d cards. %s\n", st.Deck, st.Total, askCard(&st))
		}
	case quizGradeTool.Name:
		res, err := m.quiz.Grade(ctx, m.deviceID, flashcards.Rating(args.Rating), m.idle)
		switch {
		case errors.Is(err, flashcards.ErrNoQuiz):
			b.WriteString("No quiz is running anymore. Tell the user.\n")
		case err != nil:
			fmt.Fprintf(b, "the grade failed: %s.\n", err)
		case res.Next == nil:
			fmt.Fprintf(b, "graded %s; the right answer was %q. That was the last card: %d answered, %d right at the first try. "+
				"Tell the user whether the answer was right, then that the quiz is over.\n", args.Rating, res.Back, res.Asked, res.Right)
		default:
			fmt.Fprintf(b, "graded %s; the right answer was %q. Tell the user briefly whether the answer was right (say the right answer if not). %s\n",
				args.Rating, res.Back, askCard(res.Next))
		}
	case quizStopTool.Name:
		if asked, _, ok := m.quiz.Stop(m.deviceID); ok {
			fmt.Fprintf(b, "the quiz is stopped after %d cards; the progress is saved. Tell the user.\n", asked)
		} else {
			b.WriteString("No quiz is running. Tell the user.\n")
		}
	}
}
