package agent

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"

	"github.com/dbis-ilm/personalrag/internal/rag"
)

var expandCalls atomic.Int64

// expandModel answers the expand prompt with one synonym; every other prompt
// with nothing found.
func expandModel(g *genkit.Genkit) ai.Model {
	return genkit.DefineModel(g, "test/expand", &ai.ModelOptions{Supports: &ai.ModelSupports{Multiturn: true, SystemRole: true}}, func(ctx context.Context, req *ai.ModelRequest, _ ai.ModelStreamCallback) (*ai.ModelResponse, error) {
		var p strings.Builder
		for _, m := range req.Messages {
			p.WriteString(m.Text())
		}
		answer := rag.NothingFound
		if strings.Contains(p.String(), "Synonyme") {
			expandCalls.Add(1)
			answer = "Firmenwagen"
		}
		return &ai.ModelResponse{Message: ai.NewModelTextMessage(answer)}, nil
	})
}

// A question with a word the documents do not use finds the document that
// uses another word for it: the model names the other word, the keyword
// search looks for it too, and the result is remembered for "show more".
func TestSearchWithOtherWords(t *testing.T) {
	f := setupWith(t, map[string][]byte{
		"angebot.md":    []byte("# Angebot\n\nSie erhalten einen Firmenwagen der Mittelklasse.\n"),
		"urlaub.md":     []byte("# Urlaub\n\nSie erhalten 30 Tage Urlaub im Jahr.\n"),
		"gehalt.md":     []byte("# Gehalt\n\nSie erhalten ein Gehalt von 60.000 Euro.\n"),
		"homeoffice.md": []byte("# Homeoffice\n\nSie erhalten einen Zuschuss für das Homeoffice.\n"),
	})
	ctx := context.Background()
	eng, err := rag.New(f.g, f.st, expandModel(f.g), nil)
	if err != nil {
		t.Fatal(err)
	}
	before := expandCalls.Load()
	res, err := eng.SearchN(ctx, "Dienstwagen", "", 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Expanded) != 1 || res.Expanded[0] != "Firmenwagen" {
		t.Fatalf("expanded words: %v", res.Expanded)
	}
	if len(res.Results) == 0 || !strings.HasSuffix(res.Results[0].Hit.Path, "angebot.md") {
		t.Fatalf("the document with the other word is not first: %+v", res.Results)
	}
	// "Show more" searches again for the same question: no second model call.
	if _, err := eng.SearchN(ctx, "Dienstwagen", "", 16); err != nil {
		t.Fatal(err)
	}
	if n := expandCalls.Load() - before; n != 1 {
		t.Fatalf("the model was asked %d times for the same question", n)
	}

	// Without an answer model the search is the plain one.
	plain, err := rag.New(f.g, f.st, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err = plain.SearchN(ctx, "Dienstwagen", "", 8)
	if err != nil || len(res.Expanded) != 0 {
		t.Fatalf("plain search: %+v, %v", res.Expanded, err)
	}
}
