package configured

import "testing"

func TestSpoken(t *testing.T) {
	for in, want := range map[string]string{
		`"Der Baum erwacht" from Die drei ???.`: `"Der Baum erwacht" from Die drei Fragezeichen.`,
		"Die Drei ??? is playing":               "Die Drei Fragezeichen is playing",
		"die 3 ???":                             "die 3 Fragezeichen",
		"Die drei???":                           "Die drei Fragezeichen",
		"Really???":                             "Really???", // just excited
		"Do you want all three?":                "Do you want all three?",
	} {
		if got := spoken(in); got != want {
			t.Errorf("spoken(%q) = %q, want %q", in, got, want)
		}
	}
}
