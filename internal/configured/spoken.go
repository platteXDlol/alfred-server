package configured

import "regexp"

var dreiFragezeichen = regexp.MustCompile(`(?i)\b(drei|3)\s*\?\?\?`)

// spoken writes text the way it is said, for the voice only; the screen keeps the original.
// shortcut: only the title the owner's voice could not read; add others when they turn up.
func spoken(text string) string { return dreiFragezeichen.ReplaceAllString(text, "$1 Fragezeichen") }
