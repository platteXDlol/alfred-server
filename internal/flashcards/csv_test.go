package flashcards

import (
	"errors"
	"strings"
	"testing"
)

func TestParseCSV(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		// Quizlet's default export: tab between term and definition, one card per line.
		"quizlet tab":    {"Fisch\tfish\nHund\tdog\n", "Fisch=fish|Hund=dog"},
		"comma":          {"Fisch,fish\r\nHund,dog", "Fisch=fish|Hund=dog"},
		"semicolon":      {"Fisch;fish\nder Hund;the dog, a pet", "Fisch=fish|der Hund=the dog, a pet"},
		"quotes":         {"\"Haus, das\",\"house\"\n\"zwei\nZeilen\",two lines", "Haus, das=house|zwei\nZeilen=two lines"},
		"stray quote":    {"5\" Nagel\tnail\n", "5\" Nagel=nail"},
		"trim and blank": {"\uFEFF  Fisch \t fish \n\n\nHund\tdog\n", "Fisch=fish|Hund=dog"},
		// Anki's "Notes in Plain Text" export: header lines, extra columns (tags).
		"anki":           {"#separator:tab\n#html:false\n#tags column:3\nFisch\tfish\tanimals\nHund\tdog\t\n", "Fisch=fish|Hund=dog"},
		"anki separator": {"#separator:semicolon\nFisch;fish, a\n", "Fisch=fish, a"},
	} {
		t.Run(name, func(t *testing.T) {
			cards, err := ParseCSV([]byte(tc.in))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, c := range cards {
				got = append(got, c.Front+"="+c.Back)
			}
			if strings.Join(got, "|") != tc.want {
				t.Errorf("cards = %q, want %q", strings.Join(got, "|"), tc.want)
			}
		})
	}
}

// A bad line is named with its number in the file (1-based, counting empty and header lines).
func TestParseCSVErrors(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"no back side": {"Fisch\tfish\nHund\tdog\nKatze\n", "Line 3: no back side."},
		"empty back":   {"Fisch\tfish\n\nHund\t  \n", "Line 3: no back side."},
		"empty front":  {"\tfish\n", "Line 1: no front side."},
		"too long":     {"Fisch\t" + strings.Repeat("ä", 501) + "\n", "Line 1: the back side is longer than 500 characters."},
		"not utf-8":    {"Fisch\tfish\nH\xfcnd\tdog\n", "The file is not UTF-8 text."},
		"empty":        {"\n\n#separator:tab\n", "The file has no cards."},
		"broken quote": {"Fisch\tfish\n\"Hund\tdog\n", "Line 2:"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseCSV([]byte(tc.in))
			var le *LineError
			if !errors.As(err, &le) || !strings.HasPrefix(le.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
