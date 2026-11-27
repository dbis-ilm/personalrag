package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dbis-ilm/askyourdocs"

	"github.com/dbis-ilm/personalrag/internal/rag"
)

// ---- generate ----

type GenerateIn struct {
	DocumentID int64  `json:"document_id" jsonschema:"id from list_documents or search_documents"`
	Task       string `json:"task" jsonschema:"what to create from the document, e.g. 'Schreibe fünf Prüfungsfragen zu Kapitel 3' or 'Fasse das Dokument in einem Absatz zusammen'"`
	Pages      string `json:"pages,omitempty" jsonschema:"only these pages of a paged document (PDF pages, PowerPoint slides), e.g. 1-2; use it to limit the content to a chapter and to speed the call up"`
}

type GenerateOut struct {
	Document DocumentOut   `json:"document"`
	Found    bool          `json:"found" jsonschema:"false when the text of no part suited the task"`
	Parts    []ExtractPart `json:"parts" jsonschema:"one result per processed part; long documents are split and each part is handled on its own"`
	Note     string        `json:"note,omitempty"`
}

// generate carries out a creative task on one document with the local answer
// model: the document text stays here and only the generated content leaves.
// Results are cached like extract results, under their own key.
func (s *Server) generate(ctx context.Context, in GenerateIn) (GenerateOut, outcome, error) {
	if strings.TrimSpace(in.Task) == "" {
		return GenerateOut{}, outcome{}, errors.New("empty task")
	}
	if !s.eng.HasModel() {
		return GenerateOut{}, outcome{}, errors.New("no answer model is set up in PersonalRAG")
	}
	d, err := s.sharedDocument(ctx, in.DocumentID)
	if err != nil {
		return GenerateOut{}, outcome{}, err
	}
	text, note, err := documentText(ctx, d, in.Pages)
	if err != nil {
		return GenerateOut{}, outcome{}, err
	}
	parts := askyourdocs.SplitText(text, extractPartChars)
	name := filepath.Base(d.Path)
	label := ""
	if in.Pages != "" && note == "" {
		label = "Seiten " + in.Pages + ", "
	}
	out := GenerateOut{Document: toDocumentOut(d, s.collections(ctx)), Parts: []ExtractPart{}, Note: note}
	cached := 0
	for i, p := range parts {
		key := extractKey(s.eng.ModelName(), "generate\n"+in.Task, p)
		r, hit, err := s.modelPart(ctx, key, d.ID, func(ctx context.Context) (string, error) {
			return s.eng.GeneratePart(ctx, in.Task, name, fmt.Sprintf("%sTeil %d von %d", label, i+1, len(parts)), p)
		})
		if err != nil {
			return GenerateOut{}, outcome{}, fmt.Errorf("part %d: %w", i+1, err)
		}
		if hit {
			cached++
		}
		out.Parts = append(out.Parts, ExtractPart{Part: i + 1, Of: len(parts), Result: r, Cached: hit})
		if !rag.IsNothingFound(r) {
			out.Found = true
		}
	}
	sum := fmt.Sprintf("%s, %d parts", name, len(parts))
	if in.Pages != "" {
		sum += ", pages " + in.Pages
	}
	if cached > 0 {
		sum += fmt.Sprintf(", %d from cache", cached)
	}
	return out, outcome{summary: sum}, nil
}
