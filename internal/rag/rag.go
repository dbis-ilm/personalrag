// Package rag is the query side: hybrid retrieval (vectors + FTS5, fused with
// RRF), LLM reranking and a streamed, cited answer from a local model.
package rag

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"

	"github.com/dbis-ilm/askyourdocs"

	"github.com/dbis-ilm/personalrag/internal/i18n"
	"github.com/dbis-ilm/personalrag/internal/store"
)

// PromptFS holds the .prompt files; pass it to genkit.Init with
// genkit.WithPromptFS(PromptFS) and genkit.WithPromptDir("prompts").
//
//go:embed prompts/*.prompt
var PromptFS embed.FS

const (
	candidatesPerList = 20
	maxSources        = 8
	minRelevant       = 5 // rerank score (0–10) a source needs to be used
	// contextBudget caps the source text given to the answer model, in
	// characters (~6–8k tokens; the local model runs with 16k). It holds all
	// eight sources at their usual size, so a relevant source is left out
	// only when the sources are unusually long.
	contextBudget = 24000
)

// Result is one search hit as shown to the user, numbered from 1.
type Result struct {
	N   int
	Hit store.Hit
}

// Search is the outcome of the retrieval step.
type Search struct {
	Results   []Result
	VectorErr error    // non-nil when only keyword search ran
	Expanded  []string // other words the keyword search also looked for
}

// Answer summarises a finished answer.
type Answer struct {
	Confidence askyourdocs.Confidence // high | medium | low
	Used       []int                  // source numbers given to the model
	Relevant   int                    // sources rated relevant (Used may hold fewer: budget)
	Total      int                    // sources ranked
	Fallback   bool                   // no source was clearly relevant
}

type Engine struct {
	g          *genkit.Genkit
	st         *store.Store
	llm        ai.Model
	llmConfig  any
	rerank     ai.Prompt
	qa         ai.Prompt
	qaMore     ai.Prompt
	condense   ai.Prompt
	extract    ai.Prompt
	generate   ai.Prompt
	queryDoc   ai.Prompt
	expand     ai.Prompt
	checkRules ai.Prompt
	checkFacts ai.Prompt
	checkJudge ai.Prompt

	expMu    sync.Mutex
	expCache map[string][]string // question → expansion words
}

// New wires the engine. llm may be nil (search-only mode).
func New(g *genkit.Genkit, st *store.Store, llm ai.Model, llmConfig any) (*Engine, error) {
	e := &Engine{g: g, st: st, llm: llm, llmConfig: llmConfig}
	e.rerank = genkit.LookupPrompt(g, "rerank")
	e.qa = genkit.LookupPrompt(g, "qa")
	e.qaMore = genkit.LookupPrompt(g, "qa_more")
	e.condense = genkit.LookupPrompt(g, "condense")
	e.extract = genkit.LookupPrompt(g, "extract")
	e.generate = genkit.LookupPrompt(g, "generate")
	e.queryDoc = genkit.LookupPrompt(g, "query_document")
	e.expand = genkit.LookupPrompt(g, "expand")
	e.checkRules = genkit.LookupPrompt(g, "check_rules")
	e.checkFacts = genkit.LookupPrompt(g, "check_facts")
	e.checkJudge = genkit.LookupPrompt(g, "check_judge")
	if e.rerank == nil || e.qa == nil || e.qaMore == nil || e.condense == nil || e.extract == nil || e.generate == nil || e.queryDoc == nil || e.expand == nil || e.checkRules == nil || e.checkFacts == nil || e.checkJudge == nil {
		return nil, errors.New("prompts rerank/qa/qa_more/condense/extract/generate/query_document/expand/check_rules/check_facts/check_judge not loaded")
	}
	return e, nil
}

// HasModel reports whether answers can be generated.
func (e *Engine) HasModel() bool { return e.llm != nil }

// Condense rewrites a follow-up into a standalone question using earlier
// turns. Without an answer model it falls back to prefixing the previous
// question, which still keeps its terms in the search.
//
// That prefix is also what the rewrite falls back to when its result looks
// unreliable, and it ruins a question on a new topic: the search then mixes
// both topics. So the prefix is only kept for questions that refer back.
func (e *Engine) Condense(ctx context.Context, question string, history []askyourdocs.QATurn) string {
	if len(history) == 0 {
		return question
	}
	fallback := askyourdocs.FallbackStandaloneQuestion(question, askyourdocs.TrimHistory(history))
	if e.llm == nil {
		if refersBack(question) {
			return fallback
		}
		return question
	}
	out := askyourdocs.CondenseFollowUp(ctx, e.condense, e.llm, e.llmConfig, question, history)
	if out == fallback && !refersBack(question) {
		return question
	}
	return out
}

// shortQuestion is the word count up to which a question is taken to depend
// on the previous one ("Und für den Vermieter?", "Wer hat unterschrieben?").
const shortQuestion = 3

var (
	// connectors open a question that continues the previous one.
	connectors = map[string]bool{
		"und": true, "oder": true, "aber": true, "auch": true, "dann": true, "also": true, "sowie": true,
		"and": true, "or": true, "but": true, "then": true,
	}
	// pointers are words that refer to something said before. Articles and
	// "sie" (also the formal "you") are left out: they are in nearly every
	// question and would mark all of them.
	pointers = map[string]bool{
		"dabei": true, "davon": true, "dazu": true, "damit": true, "dafür": true, "darüber": true,
		"daraus": true, "darin": true, "daran": true, "dort": true, "hierzu": true, "hierbei": true,
		"es": true, "ihm": true, "ihn": true, "ihnen": true, "dieser": true, "diese": true, "dieses": true,
		"diesem": true, "diesen": true, "jener": true, "jene": true, "jenes": true, "obige": true, "obigen": true,
		"it": true, "they": true, "them": true, "those": true, "these": true, "same": true, "above": true,
		"previous": true, "vorherige": true, "vorherigen": true, "vorher": true,
	}
)

// refersBack reports whether a question depends on the conversation before
// it: it is very short, continues with a connector, or contains a pointer
// word. Anything else is taken to be about a new topic.
func refersBack(question string) bool {
	words := strings.FieldsFunc(strings.ToLower(question), func(r rune) bool { return !isWordRune(r) })
	if len(words) <= shortQuestion || connectors[words[0]] {
		return true
	}
	for _, w := range words {
		if pointers[w] {
			return true
		}
	}
	return false
}

// MaxSources is how many results a search shows at first (and how many an
// answer is built from); "show more" asks SearchN for further ones.
const MaxSources = maxSources

// Search runs vector and keyword search and fuses them. A failing vector
// search (e.g. embedding model unreachable) degrades to keyword search.
func (e *Engine) Search(ctx context.Context, question, collectionID string) (Search, error) {
	return e.SearchN(ctx, question, collectionID, maxSources)
}

// expandedKeywordWeight is the weight of the keyword list in the fusion when
// the words of the question hit hardly anything (fewer than sparseKeywordHits
// chunks) and other words were searched for: the documents then use other
// words than the question, and what the keyword list finds with them is the
// evidence the vector search cannot give for a single word against long
// passages. A probe over 40 near-identical letters: first page 4 of 8 right
// without, 8 of 8 with.
const expandedKeywordWeight = 2

// sparseKeywordHits is the number of chunks the question's own words must hit
// to count as found. With more, the keyword search already works, and the
// other words only add to it with the normal weight: with the extra weight
// the generic ones ("Gäste" for "Gast") pushed the right minutes off the first
// page.
const sparseKeywordHits = candidatesPerList / 2

// expandTimeout bounds the model call that finds other words; a search never
// waits longer for it.
const expandTimeout = 10 * time.Second

// maxExpansions is how many other words the keyword search looks for.
const maxExpansions = 6

// maxExpansionShare is the largest share of the documents an other word may
// stand in. A word in most documents ("Gäste" in every protocol) does not tell
// them apart, and with the extra weight of the keyword list it pushes the
// right document off the first page.
const maxExpansionShare = 0.3

// expansions returns other words for the question's words (synonyms, other
// spellings, English terms) for the keyword search, or nil without an answer
// model, on an error or a timeout: then the search is the plain one. The
// answer is remembered per question, since "show more" searches again.
func (e *Engine) expansions(ctx context.Context, question, collectionID string) []string {
	if e.llm == nil {
		return nil
	}
	key := collectionID + "\x00" + question
	e.expMu.Lock()
	words, ok := e.expCache[key]
	e.expMu.Unlock()
	if ok {
		return words
	}
	cctx, cancel := context.WithTimeout(ctx, expandTimeout)
	defer cancel()
	raw, err := e.runPrompt(cctx, e.expand, map[string]any{"question": askyourdocs.SanitizeUntrusted(question)})
	if err != nil {
		slog.WarnContext(ctx, "query expansion failed, plain keyword search", "err", err)
		return nil
	}
	words = e.rareWords(ctx, parseExpansions(raw, question), collectionID)
	e.expMu.Lock()
	if e.expCache == nil || len(e.expCache) >= 256 {
		e.expCache = map[string][]string{}
	}
	e.expCache[key] = words
	e.expMu.Unlock()
	return words
}

// rareWords keeps the words that stand in at most maxExpansionShare of the
// documents; a word that cannot be counted is kept out.
func (e *Engine) rareWords(ctx context.Context, words []string, collectionID string) []string {
	var out []string
	for _, w := range words {
		share, err := e.st.KeywordDocShare(ctx, w, collectionID)
		if err != nil {
			slog.WarnContext(ctx, "counting documents for an other word failed", "word", w, "err", err)
			continue
		}
		if share <= maxExpansionShare {
			out = append(out, w)
		}
	}
	return out
}

// parseExpansions reads the model's comma-separated words: single words of
// letters, digits and hyphens, none that the question has already, at most
// maxExpansions. Anything else the model writes is dropped, so the answer
// cannot add syntax to the keyword query.
func parseExpansions(raw, question string) []string {
	asked := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(question), func(r rune) bool { return !isWordRune(r) }) {
		asked[w] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		w = strings.TrimSpace(w)
		w = strings.Trim(w, "-*•.\"' ")
		low := strings.ToLower(w)
		if w == "" || len([]rune(w)) > 30 || strings.ContainsFunc(w, func(r rune) bool { return !isWordRune(r) }) || asked[low] || seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, w)
		if len(out) == maxExpansions {
			break
		}
	}
	return out
}

func isWordRune(r rune) bool {
	return r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= 'À' && r <= 'ÿ'
}

// SearchN is Search for up to n results; the candidate lists grow with n.
// Deeper lists can reorder the fused ranking slightly, so a caller paging
// through results should skip chunks it has already shown.
func (e *Engine) SearchN(ctx context.Context, question, collectionID string, n int) (Search, error) {
	return e.search(ctx, question, collectionID, 0, n)
}

// SearchDocument is SearchN over the passages of one document. It does not
// look for other words: they tell documents apart, and here there is one.
func (e *Engine) SearchDocument(ctx context.Context, question string, documentID int64, n int) (Search, error) {
	return e.search(ctx, question, "", documentID, n)
}

func (e *Engine) search(ctx context.Context, question, collectionID string, documentID int64, n int) (Search, error) {
	var out Search
	candidates := max(candidatesPerList, n)
	var vec, kw []store.Hit
	var err error
	if documentID != 0 {
		vec, err = e.st.RetrieveDocument(ctx, question, candidates, documentID)
	} else {
		vec, err = e.st.Retrieve(ctx, question, candidates, collectionID)
	}
	if err != nil {
		slog.WarnContext(ctx, "vector search failed, keyword only", "err", err)
		out.VectorErr = err
	}
	if documentID != 0 {
		kw, err = e.st.KeywordSearchDocument(ctx, question, candidates, documentID, store.GermanStopWords)
	} else {
		kw, err = e.st.KeywordSearch(ctx, question, candidates, collectionID, store.GermanStopWords)
	}
	if err != nil {
		return out, fmt.Errorf("keyword search: %w", err)
	}
	kwWeight := 1.0
	if documentID == 0 {
		if out.Expanded = e.expansions(ctx, question, collectionID); len(out.Expanded) > 0 {
			if len(kw) < sparseKeywordHits {
				kwWeight = expandedKeywordWeight
			}
			kw, err = e.st.KeywordSearch(ctx, question+" "+strings.Join(out.Expanded, " "), candidates, collectionID, store.GermanStopWords)
			if err != nil {
				return out, fmt.Errorf("keyword search: %w", err)
			}
		}
	}

	byID := map[int64]store.Hit{}
	toDocs := func(hits []store.Hit) []*ai.Document {
		docs := make([]*ai.Document, len(hits))
		for i, h := range hits {
			if prev, ok := byID[h.ChunkID]; !ok || prev.Score < h.Score {
				byID[h.ChunkID] = h
			}
			// Key fusion on the chunk ID so identical texts in different
			// files stay separate sources.
			docs[i] = ai.DocumentFromText(strconv.FormatInt(h.ChunkID, 10), nil)
		}
		return docs
	}
	fused := askyourdocs.ReciprocalRankFusion([]askyourdocs.RankedList{
		{Docs: toDocs(vec), Weight: 1},
		{Docs: toDocs(kw), Weight: kwWeight},
	}, 60, n)

	for i, f := range fused {
		id, _ := strconv.ParseInt(f.Text, 10, 64)
		h := byID[id]
		h.Score = f.Score
		out.Results = append(out.Results, Result{N: i + 1, Hit: h})
	}
	return out, nil
}

// Answer reranks the results, picks the relevant ones and streams an answer
// that cites them by their numbers. onText receives text as it arrives.
// instructions are the user's notes for the collection ("" for none).
func (e *Engine) Answer(ctx context.Context, question, instructions string, results []Result, onText func(string)) (Answer, error) {
	if e.llm == nil {
		return Answer{}, i18n.Errorf("core.noAnswerModel")
	}
	if len(results) == 0 {
		onText(i18n.T("answer.nothingFound"))
		return Answer{Confidence: askyourdocs.ConfidenceLow}, nil
	}

	texts := make([]string, len(results))
	for i, r := range results {
		texts[i] = rerankText(r.Hit)
	}
	scores := askyourdocs.RerankScores(ctx, e.rerank, e.llm, e.llmConfig, question, texts, askyourdocs.RerankOptions{})

	sizes := make([]int, len(results))
	for i, r := range results {
		sizes[i] = len(firstNonEmpty(r.Hit.ParentText, r.Hit.Text))
	}
	used, relevant, fallback := selectSources(scores, sizes, contextBudget)
	top := 0
	for _, s := range scores {
		top = max(top, s)
	}
	conf := askyourdocs.RateConfidence(top, fallback)

	ctxText, nums := sourceContext(results, used)

	opts := askyourdocs.PromptOptions(e.llm, e.llmConfig, map[string]any{
		"context":      askyourdocs.WrapContext(ctxText),
		"question":     askyourdocs.SanitizeUntrusted(question),
		"instructions": Instructions(instructions),
	})
	opts = append(opts, ai.WithStreaming(func(_ context.Context, c *ai.ModelResponseChunk) error {
		if t := c.Text(); t != "" {
			onText(t)
		}
		return nil
	}))
	if _, err := e.qa.Execute(ctx, opts...); err != nil {
		return Answer{}, err
	}

	return Answer{Confidence: conf, Used: nums, Relevant: relevant, Total: len(results), Fallback: fallback}, nil
}

// rerankText is the passage as the reranker sees it: the document name and
// the heading path in front, because the reranker reads only the start of a
// passage and similar passages of different documents (regulations with the
// same structure) can otherwise not be told apart.
func rerankText(h store.Hit) string {
	head := filepath.Base(h.Path)
	if s := firstNonEmpty(h.Breadcrumb, h.Section); s != "" {
		head += " > " + s
	}
	return head + "\n" + h.Text
}

// sourceContext renders the chosen sources for a prompt, in source order,
// and returns their numbers.
func sourceContext(results []Result, used []int) (string, []int) {
	var b strings.Builder
	nums := make([]int, 0, len(used))
	sorted := append([]int(nil), used...)
	sort.Ints(sorted)
	for _, i := range sorted {
		r := results[i]
		nums = append(nums, r.N)
		fmt.Fprintf(&b, "[%d] Dokument: %s", r.N, filepath.Base(r.Hit.Path))
		if p := Pages(r.Hit.Pages); p != "" {
			fmt.Fprintf(&b, ", Seite %s", p)
		}
		if s := firstNonEmpty(r.Hit.Section, r.Hit.Breadcrumb); s != "" {
			fmt.Fprintf(&b, ", Abschnitt: %s", s)
		}
		b.WriteString("\n")
		b.WriteString(firstNonEmpty(r.Hit.ParentText, r.Hit.Text))
		b.WriteString("\n\n")
	}
	return b.String(), nums
}

// NothingNew is what the qa_more prompt answers when further sources add
// nothing.
const NothingNew = "(nothing new)"

// MoreAnswer is the outcome of AnswerMore.
type MoreAnswer struct {
	Text     string // addition to the answer; "" if the sources add nothing
	Used     []int  // source numbers given to the model
	Relevant int    // sources rated relevant
}

// AnswerMore rates further sources of a question and, if any is relevant,
// writes what they add to the previous answer. previous is cut to its last
// 6,000 characters to leave room for the sources.
func (e *Engine) AnswerMore(ctx context.Context, question, instructions, previous string, results []Result) (MoreAnswer, error) {
	if e.llm == nil {
		return MoreAnswer{}, i18n.Errorf("core.noAnswerModel")
	}
	if len(results) == 0 {
		return MoreAnswer{}, nil
	}
	texts := make([]string, len(results))
	sizes := make([]int, len(results))
	for i, r := range results {
		texts[i] = rerankText(r.Hit)
		sizes[i] = len(firstNonEmpty(r.Hit.ParentText, r.Hit.Text))
	}
	scores := askyourdocs.RerankScores(ctx, e.rerank, e.llm, e.llmConfig, question, texts, askyourdocs.RerankOptions{})
	used, relevant, fallback := selectSources(scores, sizes, contextBudget)
	if fallback {
		return MoreAnswer{}, nil
	}
	ctxText, nums := sourceContext(results, used)
	if r := []rune(previous); len(r) > 6000 {
		previous = "…" + string(r[len(r)-6000:])
	}
	resp, err := e.qaMore.Execute(ctx, askyourdocs.PromptOptions(e.llm, e.llmConfig, map[string]any{
		"context":      askyourdocs.WrapContext(ctxText),
		"previous":     askyourdocs.SanitizeUntrusted(previous),
		"question":     askyourdocs.SanitizeUntrusted(question),
		"instructions": Instructions(instructions),
	})...)
	if err != nil {
		return MoreAnswer{}, err
	}
	text := strings.TrimSpace(resp.Text())
	if text == NothingNew || strings.Contains(text, NothingNew) && len(text) < len(NothingNew)+20 {
		text = ""
	}
	return MoreAnswer{Text: text, Used: nums, Relevant: relevant}, nil
}

// selectSources picks the sources for the answer: every source rated
// relevant, best first, while their text fits budget characters (the best
// one always). Without a relevant source it falls back to the three best.
// used holds indexes into scores; relevant counts the sources rated
// relevant, used or not.
func selectSources(scores, sizes []int, budget int) (used []int, relevant int, fallback bool) {
	order := make([]int, len(scores))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return scores[order[a]] > scores[order[b]] })
	spent := 0
	for _, i := range order {
		if scores[i] < minRelevant {
			continue
		}
		relevant++
		if len(used) > 0 && spent+sizes[i] > budget {
			continue // a later, shorter source may still fit
		}
		used = append(used, i)
		spent += sizes[i]
	}
	if len(used) == 0 {
		return order[:min(3, len(order))], 0, true
	}
	return used, relevant, false
}

// Pages normalises a chunk's page range; non-paged formats report "0" or "1".
func Pages(p string) string {
	if p == "" || p == "0" {
		return ""
	}
	return p
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// NothingFound is what the extract prompt answers for a part without a match.
const NothingFound = "(nothing found)"

// IsNothingFound also accepts the German marker of results cached before
// the marker became English.
func IsNothingFound(s string) bool {
	return s == NothingFound || s == "(nichts gefunden)"
}

// ModelName identifies the answer model, e.g. for cache keys; "" without one.
func (e *Engine) ModelName() string {
	if e.llm == nil {
		return ""
	}
	return e.llm.Name()
}

// ExtractPart applies instruction to one part of a document with the answer
// model. part labels it for the model, e.g. "Seiten 1-2, Teil 1 von 3".
func (e *Engine) ExtractPart(ctx context.Context, instruction, document, part, text string) (string, error) {
	if e.llm == nil {
		return "", errors.New("kein Antwortmodell eingerichtet")
	}
	resp, err := e.extract.Execute(ctx, askyourdocs.PromptOptions(e.llm, e.llmConfig, map[string]any{
		"instruction": askyourdocs.SanitizeUntrusted(instruction),
		"document":    askyourdocs.SanitizeUntrusted(document),
		"part":        part,
		"text":        askyourdocs.WrapUntrusted("document", text),
	})...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Text()), nil
}

// GeneratePart carries out task (exam questions, a summary, an explanation)
// on one part of a document with the answer model. The prompt grounds the
// result in the text, cites pages and marks additions. part labels it, as
// for ExtractPart.
func (e *Engine) GeneratePart(ctx context.Context, task, document, part, text string) (string, error) {
	return e.runPrompt(ctx, e.generate, map[string]any{
		"task":     askyourdocs.SanitizeUntrusted(task),
		"document": askyourdocs.SanitizeUntrusted(document),
		"part":     part,
		"text":     askyourdocs.WrapUntrusted("document", text),
	})
}

// AnswerDocument answers question from the text of one document, which must
// fit the model's context whole. The text keeps its [Page n] markers, so the
// answer can name pages.
func (e *Engine) AnswerDocument(ctx context.Context, question, document, text string) (string, error) {
	return e.runPrompt(ctx, e.queryDoc, map[string]any{
		"question": askyourdocs.SanitizeUntrusted(question),
		"document": askyourdocs.SanitizeUntrusted(document),
		"text":     askyourdocs.WrapUntrusted("document", text),
	})
}

// ContextBudget is the number of characters of source text one answer is
// built from.
const ContextBudget = contextBudget

// CheckRulesPart asks the answer model for the checkable rules in one part
// of a rule document; scope says which rules count (may be empty). The
// answer is JSON, see the check_rules prompt.
func (e *Engine) CheckRulesPart(ctx context.Context, scope, document, part, text string) (string, error) {
	return e.runPrompt(ctx, e.checkRules, map[string]any{
		"scope":    askyourdocs.SanitizeUntrusted(scope),
		"document": askyourdocs.SanitizeUntrusted(document),
		"part":     part,
		"text":     askyourdocs.WrapUntrusted("document", text),
	})
}

// CheckFactsPart asks the answer model for the values of questions (one
// "name: question" per line) in one part of the checked document. The
// answer is JSON, see the check_facts prompt.
func (e *Engine) CheckFactsPart(ctx context.Context, questions, document, part, text string) (string, error) {
	return e.runPrompt(ctx, e.checkFacts, map[string]any{
		"questions": askyourdocs.SanitizeUntrusted(questions),
		"document":  askyourdocs.SanitizeUntrusted(document),
		"part":      part,
		"text":      askyourdocs.WrapUntrusted("document", text),
	})
}

// CheckJudgePart asks the answer model to judge rules about the content or
// form of the document (one "name: rule" per line) on one part of it. The
// answer is JSON, see the check_judge prompt.
func (e *Engine) CheckJudgePart(ctx context.Context, rules, document, part, text string) (string, error) {
	return e.runPrompt(ctx, e.checkJudge, map[string]any{
		"rules":    askyourdocs.SanitizeUntrusted(rules),
		"document": askyourdocs.SanitizeUntrusted(document),
		"part":     part,
		"text":     askyourdocs.WrapUntrusted("document", text),
	})
}

func (e *Engine) runPrompt(ctx context.Context, p ai.Prompt, in map[string]any) (string, error) {
	if e.llm == nil {
		return "", errors.New("kein Antwortmodell eingerichtet")
	}
	resp, err := p.Execute(ctx, askyourdocs.PromptOptions(e.llm, e.llmConfig, in)...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Text()), nil
}

// MaxInstructions caps the user's notes for a collection (characters).
const MaxInstructions = 2000

// Instructions prepares the user's notes for a prompt: trimmed, capped at
// MaxInstructions and without the tag that encloses them. They come from the
// user, not from documents, but are still kept below the prompts' rules.
func Instructions(text string) string {
	text = strings.TrimSpace(strings.NewReplacer("<hinweise>", "", "</hinweise>", "").Replace(text))
	if r := []rune(text); len(r) > MaxInstructions {
		text = strings.TrimSpace(string(r[:MaxInstructions]))
	}
	return text
}
