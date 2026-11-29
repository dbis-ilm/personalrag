package rag

import (
	"slices"
	"testing"
)

// The model's answer becomes plain words for the keyword query: nothing it
// adds can bring in query syntax, and words the question has are dropped.
func TestParseExpansions(t *testing.T) {
	for _, c := range []struct {
		name, raw, question string
		want                []string
	}{
		{"comma separated", "Firmenwagen, Dienstfahrzeug, Geschäftsauto", "Dienstwagen", []string{"Firmenwagen", "Dienstfahrzeug", "Geschäftsauto"}},
		{"question's own word and duplicates", "dienstwagen, Firmenwagen, firmenwagen", "Wo steht der Dienstwagen?", []string{"Firmenwagen"}},
		{"lines and bullets", "- Firmenwagen\n* Dienstfahrzeug\n", "Dienstwagen", []string{"Firmenwagen", "Dienstfahrzeug"}},
		{"phrases and syntax are dropped", "Firmen wagen, \"x\" OR y*, NEAR(a b), Firmen-Auto", "Dienstwagen", []string{"Firmen-Auto"}},
		{"empty answer", "", "Dienstwagen", nil},
		{"at most six", "a1, b2, c3, d4, e5, f6, g7, h8", "x", []string{"a1", "b2", "c3", "d4", "e5", "f6"}},
		{"explanation instead of words", "(nothing found)", "Dienstwagen", nil},
	} {
		if got := parseExpansions(c.raw, c.question); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q → %v, want %v", c.name, c.raw, got, c.want)
		}
	}
}
