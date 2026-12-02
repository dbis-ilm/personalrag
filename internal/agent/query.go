package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dbis-ilm/askyourdocs"

	"github.com/dbis-ilm/personalrag/internal/rag"
)

// ---- query_document ----

type QueryDocumentIn struct {
	DocumentID int64  `json:"document_id" jsonschema:"id from list_documents or search_documents"`
	Question   string `json:"question" jsonschema:"what to know about this document, in natural language"`
	Pages      string `json:"pages,omitempty" jsonschema:"only these pages of a paged document (PDF pages, PowerPoint slides), e.g. 1-2"`
}

// QuerySource is a passage a passage-based answer rests on.
type QuerySource struct {
	N       int    `json:"n" jsonschema:"the number the answer cites as [n]"`
	Pages   string `json:"pages,omitempty"`
	Section string `json:"section,omitempty"`
}

type QueryDocumentOut struct {
	Document DocumentOut   `json:"document"`
	Answer   string        `json:"answer" jsonschema:"grounded in the document; names pages as (S. n), or cites passages as [n] when sources are listed"`
	Whole    bool          `json:"whole_document" jsonschema:"true when the model read the whole text (or the selected pages); false when the answer rests on the passages listed in sources"`
	Sources  []QuerySource `json:"sources,omitempty" jsonschema:"the passages the answer rests on; only for a document too long to read whole"`
	Note     string        `json:"note,omitempty"`
}

// queryDocument answers a question about one document with the local answer
// model. A document that fits the model's context goes in whole, with its
// page markers, so nothing depends on retrieval and pages are exact. A longer
// one is searched (vector and keyword, limited to the document) and answered
// from the best passages, like the answer mode; for what spans a long
// document as a whole, use extract or generate, which read every part.
func (s *Server) queryDocument(ctx context.Context, in QueryDocumentIn) (QueryDocumentOut, outcome, error) {
	if strings.TrimSpace(in.Question) == "" {
		return QueryDocumentOut{}, outcome{}, errors.New("empty question")
	}
	if !s.eng.HasModel() {
		return QueryDocumentOut{}, outcome{}, errors.New("no answer model is set up in PersonalRAG; use read_document")
	}
	d, err := s.sharedDocument(ctx, in.DocumentID)
	if err != nil {
		return QueryDocumentOut{}, outcome{}, err
	}
	text, note, err := documentText(ctx, d, in.Pages)
	if err != nil {
		return QueryDocumentOut{}, outcome{}, err
	}
	name := filepath.Base(d.Path)
	out := QueryDocumentOut{Document: toDocumentOut(d, s.collections(ctx)), Note: note}

	if len(text) <= rag.ContextBudget {
		key := extractKey(s.eng.ModelName(), "query_document\n"+in.Question, text)
		ans, hit, err := s.modelPart(ctx, key, d.ID, func(ctx context.Context) (string, error) {
			return s.eng.AnswerDocument(ctx, in.Question, name, text)
		})
		if err != nil {
			return QueryDocumentOut{}, outcome{}, err
		}
		out.Answer, out.Whole = ans, true
		sum := name + ", whole document"
		if hit {
			sum += ", from cache"
		}
		return out, outcome{summary: sum}, nil
	}

	// note is set when the format has no pages: then they select nothing.
	var sel func(int) bool
	if note == "" {
		if sel, err = askyourdocs.ParsePages(in.Pages); err != nil {
			return QueryDocumentOut{}, outcome{}, err
		}
	}
	found, err := s.eng.SearchDocument(ctx, in.Question, d.ID, rag.MaxSources*2)
	if err != nil {
		return QueryDocumentOut{}, outcome{}, err
	}
	var results []rag.Result
	for _, r := range found.Results {
		if sel == nil || hitInPages(r.Hit.Pages, sel) {
			r.N = len(results) + 1
			results = append(results, r)
		}
	}
	var b strings.Builder
	ans, err := s.eng.Answer(ctx, in.Question, "", results, func(t string) { b.WriteString(t) })
	if err != nil {
		return QueryDocumentOut{}, outcome{}, err
	}
	out.Answer = strings.TrimSpace(b.String())
	for _, n := range ans.Used {
		h := results[n-1].Hit
		out.Sources = append(out.Sources, QuerySource{N: n, Pages: rag.Pages(h.Pages), Section: firstNonEmpty(h.Section, h.Breadcrumb)})
	}
	out.Note = strings.TrimSpace(out.Note + " The document is too long to read whole: the answer rests on the best passages only.")
	return out, outcome{summary: fmt.Sprintf("%s, %d passages", name, len(out.Sources))}, nil
}

// hitInPages reports whether a chunk's page range ("3" or "3-4") has a page
// the selection contains.
func hitInPages(pages string, sel func(int) bool) bool {
	from, to, ok := strings.Cut(pages, "-")
	a, err := strconv.Atoi(strings.TrimSpace(from))
	if err != nil {
		return false
	}
	z := a
	if ok {
		if z, err = strconv.Atoi(strings.TrimSpace(to)); err != nil {
			return false
		}
	}
	for p := a; p <= z; p++ {
		if sel(p) {
			return true
		}
	}
	return false
}
