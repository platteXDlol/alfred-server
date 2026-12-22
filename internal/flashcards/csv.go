package flashcards

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// MaxSide is the longest front or back in characters (contract: CardInput).
const MaxSide = 500

// LineError is a problem in an import file; Line is 0 when it is about the whole file.
type LineError struct {
	Line int
	Msg  string
}

func (e *LineError) Error() string {
	if e.Line == 0 {
		return e.Msg
	}
	return fmt.Sprintf("Line %d: %s", e.Line, e.Msg)
}

// Anki's plain-text export names its separator in a header line.
var ankiSeparators = map[string]rune{"tab": '\t', "comma": ',', "semicolon": ';', "pipe": '|', "space": ' '}

// ParseCSV reads cards from a Quizlet, Anki or spreadsheet export: front and back in the first two
// fields (more are ignored), separated by tab, semicolon or comma, detected from the first card line.
// Front and back are trimmed.
func ParseCSV(data []byte) ([]Card, error) {
	if !utf8.Valid(data) {
		return nil, &LineError{Msg: "The file is not UTF-8 text."}
	}
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	// Anki writes "#separator:tab", "#html:false", … before the notes; they are no cards.
	lines := strings.SplitAfter(string(data), "\n")
	skip, sep := 0, rune(0)
	for ; skip < len(lines) && (strings.HasPrefix(lines[skip], "#") || strings.TrimSpace(lines[skip]) == ""); skip++ {
		if v, ok := strings.CutPrefix(strings.TrimSpace(lines[skip]), "#separator:"); ok {
			sep = ankiSeparators[strings.ToLower(v)]
		}
	}
	if skip == len(lines) {
		return nil, &LineError{Msg: "The file has no cards."}
	}
	if sep == 0 {
		sep = detect(lines[skip])
	}
	r := csv.NewReader(strings.NewReader(strings.Join(lines[skip:], "")))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = sep, -1, true // Quizlet does not quote: a lone " is text
	var cards []Card
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if pe, ok := errors.AsType[*csv.ParseError](err); ok {
			return nil, &LineError{Line: pe.StartLine + skip, Msg: "the quotes do not match."}
		} else if err != nil {
			return nil, err
		}
		line, _ := r.FieldPos(0)
		line += skip
		front := strings.TrimSpace(rec[0])
		back := ""
		if len(rec) > 1 {
			back = strings.TrimSpace(rec[1])
		}
		switch {
		case front == "" && back == "" && len(rec) <= 2:
			continue // a line of separators only
		case front == "":
			return nil, &LineError{Line: line, Msg: "no front side."}
		case back == "":
			return nil, &LineError{Line: line, Msg: "no back side."}
		case utf8.RuneCountInString(front) > MaxSide:
			return nil, &LineError{Line: line, Msg: fmt.Sprintf("the front side is longer than %d characters.", MaxSide)}
		case utf8.RuneCountInString(back) > MaxSide:
			return nil, &LineError{Line: line, Msg: fmt.Sprintf("the back side is longer than %d characters.", MaxSide)}
		}
		cards = append(cards, Card{Front: front, Back: back})
	}
	if len(cards) == 0 {
		return nil, &LineError{Msg: "The file has no cards."}
	}
	return cards, nil
}

// detect picks the separator of a line: tab if there is one (Quizlet; a tab is never text, and
// Quizlet's lone quotes must not hide it), else semicolon or comma, counted outside quotes.
func detect(line string) rune {
	if strings.ContainsRune(line, '\t') {
		return '\t'
	}
	semicolons, quoted := 0, false
	for _, c := range line {
		switch {
		case c == '"':
			quoted = !quoted
		case c == ';' && !quoted:
			semicolons++
		}
	}
	if semicolons > 0 {
		return ';'
	}
	return ','
}
