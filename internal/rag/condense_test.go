package rag

import (
	"context"
	"testing"

	"github.com/dbis-ilm/askyourdocs"
)

func TestRefersBack(t *testing.T) {
	for q, want := range map[string]bool{
		"Und für den Vermieter?":                                      true, // short, connector
		"Wer hat unterschrieben?":                                     true, // short
		"Muss sie schriftlich erfolgen, und bis wann genau?":          false,
		"Und wie sieht es mit den Fristen für Berufungsangebote aus?": true, // connector
		"Welche Konditionen gelten dafür im Detail?":                  true, // pointer
		"Was steht in diesem Vertrag zur Kündigung?":                  true, // pointer
		"Wie war das Ergebnis der Sitzung vom 7. Juli 2026?":          false,
		"Welche Rechnungen von Müller sind noch offen?":               false,
		"What are the payment terms of the supplier contract?":        false,
		"And what about the deadline?":                                true,
		"Does it cover water damage as well?":                         true,
	} {
		if got := refersBack(q); got != want {
			t.Errorf("refersBack(%q) = %v, want %v", q, got, want)
		}
	}
}

// Without an answer model the previous question is prefixed, but only to a
// question that refers back; a new topic must not inherit the old one.
func TestCondenseWithoutModel(t *testing.T) {
	e := &Engine{}
	history := []askyourdocs.QATurn{{Question: "Wie lange ist die Kündigungsfrist des Mietvertrags?", Answer: "Drei Monate."}}

	if got := e.Condense(context.Background(), "Und muss sie schriftlich erfolgen?", history); got != history[0].Question+" Und muss sie schriftlich erfolgen?" {
		t.Errorf("follow-up: %q", got)
	}
	newTopic := "Welche Rechnungen von Müller sind noch offen?"
	if got := e.Condense(context.Background(), newTopic, history); got != newTopic {
		t.Errorf("new topic must stay as asked, got %q", got)
	}
	if got := e.Condense(context.Background(), newTopic, nil); got != newTopic {
		t.Errorf("no history: %q", got)
	}
}
