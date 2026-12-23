package configured

import (
	"slices"
	"strings"
)

// questionWords start a question in English or German. "Can you" and "kannst du" are left out:
// "Can you turn off the light?" is a command.
// shortcut: other languages go to the fast model as before; add their words when someone needs it.
var questionWords = strings.Fields(`what what's whats who who's whose when when's where where's why how how's which
	is isn't are aren't was wasn't were am does doesn't did didn't has
	wer wen wem wessen wann wo woher wohin warum wieso weshalb wie welche welcher welches welchen wieviel
	ist sind war waren bin hat habe haben gibt`)

// isQuestion reports whether text asks for something instead of ordering it, so the fast model must
// not get it: a small model picks some tool of the home for any question (T36).
func isQuestion(text, assistant string) bool {
	text = strings.TrimSpace(strings.ToLower(strings.ReplaceAll(text, "’", "'")))
	if strings.HasSuffix(text, ".") || strings.HasSuffix(text, "!") {
		return false // "When I say good night, turn all off."
	}
	words := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\n,.;:!?", r) })
	skip := append(strings.Fields("hey hi hello hallo ok okay so and und also"), strings.Fields(strings.ToLower(assistant))...)
	for len(words) > 0 && slices.Contains(skip, words[0]) {
		words = words[1:]
	}
	if len(words) == 0 || !slices.Contains(questionWords, words[0]) {
		return false
	}
	// Suggestions: "What about turning off …", "How about …", "Why don't you …".
	return len(words) < 2 || !slices.Contains([]string{"about", "don't"}, words[1])
}
