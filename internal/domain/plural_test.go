package domain

import "testing"

func TestPlural(t *testing.T) {
	for n, want := range map[int]string{0: "рухів", 1: "рух", 2: "рухи", 4: "рухи", 5: "рухів", 11: "рухів",
		12: "рухів", 14: "рухів", 21: "рух", 22: "рухи", 111: "рухів", 112: "рухів", 121: "рух"} {
		if got := Plural(n, "рух", "рухи", "рухів"); got != want {
			t.Errorf("%d %s, чекали %s", n, got, want)
		}
	}
}
