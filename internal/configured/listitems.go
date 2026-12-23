package configured

import "regexp"

var (
	listWord    = regexp.MustCompile(`(?i)\b(list|\p{L}*liste)\b`)
	severalWord = regexp.MustCompile(`(?i),|&|\b(and|und)\b`)
)

// severalListItems reports a sentence about a list that may name several items. Home Assistant's
// own command adds "eggs and butter" as one item, so the full model gets these (T42).
// shortcut: English and German words only; in other languages it stays one item.
func severalListItems(text string) bool {
	return listWord.MatchString(text) && severalWord.MatchString(text)
}
