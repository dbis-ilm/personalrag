package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"
	"go.starlark.net/starlark"

	"github.com/dbis-ilm/personalrag/internal/rag"
	"github.com/dbis-ilm/personalrag/internal/store"
)

// The in-app agent: the user's answer model plans and calls the document
// tools itself (Genkit's tool loop), with a sandboxed calculator for exact
// counts and tables. It reads every collection, since it works for the
// user inside the app, and never writes.

// AgentClient names the in-app agent in the access log.
const AgentClient = "PersonalRAG Agent"

// Step is one tool call of the agent, for showing progress.
type Step struct {
	Tool    string        `json:"tool"`
	Input   string        `json:"input"`
	Summary string        `json:"summary"`
	Error   string        `json:"error,omitempty"`
	Took    time.Duration `json:"took"`
}

type stepKey struct{}

// runKey holds the run's notebook: every tool result, so calc can work on
// the data without the model retyping it.
type runKey struct{}

type notebook struct {
	mu      sync.Mutex
	entries []*starlark.Dict

	// state is the dict `state` of calc scripts: what one call keeps for
	// the next. calcMu lets one script at a time use it.
	calcMu sync.Mutex
	state  *starlark.Dict
	// vars are the top-level variables of the calc calls so far (and the
	// last result); models expect them to last, as in a notebook.
	vars starlark.StringDict
}

// add records a tool result as {tool, input, document, document_id, text,
// result}: the call's arguments and the tool's whole result as dicts, the
// document it is about and the text of the result (for extract the lines
// found, for read_document the text). Models look for these by guessing.
func (n *notebook) add(tool string, input any, documentID int64, document, text string, result any) {
	d := starlark.NewDict(6)
	_ = d.SetKey(starlark.String("tool"), starlark.String(tool))
	_ = d.SetKey(starlark.String("input"), toStarlark(input))
	_ = d.SetKey(starlark.String("document"), starlark.String(document))
	_ = d.SetKey(starlark.String("document_id"), starlark.MakeInt64(documentID))
	_ = d.SetKey(starlark.String("text"), starlark.String(text))
	_ = d.SetKey(starlark.String("result"), toStarlark(result))
	d.Freeze()
	n.mu.Lock()
	n.entries = append(n.entries, d)
	n.mu.Unlock()
}

// toStarlark converts a Go value to Starlark through JSON: objects to
// dicts, arrays to lists, whole numbers to ints.
func toStarlark(v any) starlark.Value {
	b, err := json.Marshal(v)
	if err != nil {
		return starlark.None
	}
	var x any
	if err := json.Unmarshal(b, &x); err != nil {
		return starlark.None
	}
	return fromJSON(x)
}

func fromJSON(x any) starlark.Value {
	switch x := x.(type) {
	case map[string]any:
		d := starlark.NewDict(len(x))
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			_ = d.SetKey(starlark.String(k), fromJSON(x[k]))
		}
		return d
	case []any:
		l := make([]starlark.Value, len(x))
		for i, e := range x {
			l[i] = fromJSON(e)
		}
		return starlark.NewList(l)
	case string:
		return starlark.String(x)
	case bool:
		return starlark.Bool(x)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return starlark.MakeInt64(int64(x))
		}
		return starlark.Float(x)
	}
	return starlark.None
}

func (n *notebook) list() *starlark.List {
	n.mu.Lock()
	defer n.mu.Unlock()
	vals := make([]starlark.Value, len(n.entries))
	for i, e := range n.entries {
		vals[i] = e
	}
	l := starlark.NewList(vals)
	l.Freeze()
	return l
}

// resultText turns a tool result into the document it is about (id and
// name) and its plain text: extract results joined, a read document's
// text, else JSON.
func resultText(out any) (id int64, document, text string) {
	switch o := out.(type) {
	case ExtractOut:
		var parts []string
		for _, p := range o.Parts {
			if !rag.IsNothingFound(p.Result) {
				parts = append(parts, p.Result)
			}
		}
		return o.Document.ID, o.Document.Name, strings.Join(parts, "\n")
	case GenerateOut:
		var parts []string
		for _, p := range o.Parts {
			if !rag.IsNothingFound(p.Result) {
				parts = append(parts, p.Result)
			}
		}
		return o.Document.ID, o.Document.Name, strings.Join(parts, "\n\n")
	case ReadDocumentOut:
		return o.Document.ID, o.Document.Name, o.Text
	}
	b, _ := json.Marshal(out)
	return 0, "", string(b)
}

// WithSteps returns a context whose agent tool calls are reported to fn.
func WithSteps(ctx context.Context, fn func(Step)) context.Context {
	return context.WithValue(ctx, stepKey{}, fn)
}

// InApp returns a server for the in-app agent: it sees all collections.
func (s *Server) InApp() *Server {
	c := *s
	c.all = true
	return &c
}

// TextLocal returns a server whose results carry no document text: no
// read_document, and search returns where passages are, not their text.
// Text is then read only by extract, i.e. by the answer model; with a local
// answer model and a remote agent model, document text stays here.
func (s *Server) TextLocal() *Server {
	c := *s
	c.noText = true
	return &c
}

// TextIsLocal reports whether the server keeps document text out of its
// results.
func (s *Server) TextIsLocal() bool { return s.noText }

// Tools registers the agent's tools on g (once per Genkit instance).
func (s *Server) Tools(g *genkit.Genkit) []ai.ToolRef {
	search := "Hybrid search over the documents; returns the most relevant passages with document id, name, pages and text. Use it to find where something is, not to cover everything."
	if s.noText {
		search = "Hybrid search over the documents; returns where the most relevant passages are (document id, name, pages, section) without their text, which stays on the user's computer. Then use extract on those documents (and pages) to get what you need."
	}
	tools := []ai.ToolRef{
		defineTool(g, s, "list_collections", "Lists the document collections with their ids.", s.listCollections),
		defineTool(g, s, "list_documents", "Lists documents (id, name, format, pages, status), filterable by collection, folder, format and modification date, paged. Use it to cover every document of a collection.", s.listDocuments),
		defineTool(g, s, "search_documents", search, s.searchDocuments),
		defineTool(g, s, "extract", "Runs an instruction over one document with the local model and returns only the result per part, e.g. 'list the names under Anwesend, one per line'. Prefer it over reading long documents. pages limits it to part of the document, stop_after_match ends it at the first part with a result. Without them it reads the whole document: slow, and text elsewhere that merely resembles what is asked can produce false results.", s.extract),
		defineTool(g, s, "generate", "Creates content from one document with the local model: exam questions, a summary, an explanation. Grounded in the document text, with page references; its own additions are marked \"Ergänzung:\". Works also when the document text stays on this computer. pages limits it to a chapter; a long document is split and each part is handled on its own, so ask per chapter for a coherent result.", s.generate),
		defineTool(g, s, "query_document", "Answers a question about one document with the local model, grounded in its text, with page references (S. n). A document that fits the model is read whole; a longer one is answered from its best passages, listed as sources. Works also when the document text stays on this computer. pages limits it to a chapter. For what spans a whole long document (a summary, every item), use generate or extract.", s.queryDocument),
		defineTool(g, s, "check", "Checks one document against the rules of another (e.g. a thesis against examination regulations) with the local model: per rule met, violated or cannot tell, with reason and page. Numbers and required items are decided by evaluating the rule, not by the model; rules about style, language or structure are judged by the model and count only with a quote that is in the document (judged: true). Rules in several documents: call it once per rule document. Rules marked cannot tell still need reading (extract, read_document).", s.check),
	}
	if !s.noText {
		tools = append(tools, defineTool(g, s, "read_document", "Returns the text of one document, paged by characters, with [Page n] markers; optionally only some pages.", s.readDocument))
	}
	calcDesc := `Runs Starlark (a Python dialect: lists, dicts, loops, functions, sorted, len, str methods; json.decode/encode) to count, sum, sort or build tables exactly. The results of all earlier tool calls are in the list ` + "`outputs`" + `, in call order; each is a dict with the keys tool, input (the arguments, a dict), document (the file name), document_id, text (for extract: the lines found; for read_document: the text) and result (the tool's whole result as a dict, e.g. result["parts"][0]["result"] for extract). Work on outputs instead of retyping data.
For a task over many documents, call the document tools from the script instead of one tool call per document: ` + "`" + strings.Join(s.scriptToolNames(), "`, `") + "`" + ` take the same keyword arguments as the tools and return what they return as a dict, e.g. ` + "`for d in list_documents(collection_id=\"c1\")[\"documents\"]: r = extract(document_id=d[\"id\"], instruction=\"...\")`" + `; a failing call returns {"error": "..."} and the script goes on, so check for "error". The calls run one after another; each appears as a step. Also available: 'math', 'time' (parse_time, duration; no clock), 'normalize_name(line)' (strips bullets, numbers and spaces from a list line), 'count_by(items, key=None)' (dict item to count, highest first) and 'table(rows, columns=None, format="markdown"|"csv")'. Variables, functions and 'result' of a call last until the end of the run, read-only: build a new value instead of changing one (xs = xs + [x]); the dict 'state' can be changed in place. Not Python: no f-strings (use "a %s" % x or "a {}".format(x)), no imports, no try/except; escape a quote inside a string with a backslash or use the other kind of quote. print() output and the variable ` + "`result`" + ` are returned. No files, no network.`
	return append(tools, genkit.DefineTool(g, "calc", calcDesc, s.calc))
}

// ToolResult wraps a tool's output for the agent. A failing call (e.g. a
// page range the tool cannot read) comes back as Error instead of ending
// the whole run, so the model can correct the call.
type ToolResult[Out any] struct {
	Result *Out   `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

// callTool runs one tool call of the agent with what every call gets: an
// access log entry, a step event for the UI and an entry in the run's
// notebook. The model calls it as a tool, a calc script as a builtin.
func callTool[In, Out any](ctx context.Context, s *Server, name string, fn toolFunc[In, Out], in In) (Out, error) {
	started := time.Now()
	out, oc, err := fn(ctx, in)
	step := Step{Tool: name, Input: summarizeInput(in), Summary: oc.summary, Took: time.Since(started)}
	e := store.AccessEntry{Client: AgentClient, Tool: name, Request: step.Input, Result: oc.summary, Kind: "ok", Duration: step.Took}
	switch {
	case err != nil:
		step.Error, e.Kind, e.Result = err.Error(), "error", err.Error()
	case oc.warn:
		e.Kind = "warn"
	}
	if lerr := s.st.LogAccess(context.WithoutCancel(ctx), e); lerr != nil {
		slog.Warn("agent: access log failed", "err", lerr)
	}
	if report, ok := ctx.Value(stepKey{}).(func(Step)); ok {
		report(step)
	}
	if nb, ok := ctx.Value(runKey{}).(*notebook); ok && err == nil {
		id, doc, text := resultText(out)
		nb.add(name, in, id, doc, text, out)
	}
	return out, err
}

func defineTool[In, Out any](g *genkit.Genkit, s *Server, name, desc string, fn toolFunc[In, Out]) ai.ToolRef {
	return genkit.DefineTool(g, name, desc, func(tc *ai.ToolContext, in In) (ToolResult[Out], error) {
		out, err := callTool(tc.Context, s, name, fn, in)
		if err != nil {
			if tc.Context.Err() != nil {
				return ToolResult[Out]{}, err // cancelled: stop the run
			}
			return ToolResult[Out]{Error: err.Error()}, nil
		}
		return ToolResult[Out]{Result: &out}, nil
	})
}

// ---- run ----

// agentSystem guides the model; it extends the MCP instructions.
const agentSystem = instructions + `
You are the assistant inside PersonalRAG and work only with the tools above. Plan the steps the task needs, then carry them out.
- For "all", "every", lists, counts and tables: cover every relevant document (list_documents, then extract or read_document per document). Do not stop after a few.
- When the same extraction runs over many documents, call the tool by hand on one or two of them first, to see where the information sits (then pass pages or stop_after_match) and what the result looks like. Do not go on by hand for the rest.
- To write something from a document (exam questions, a summary, an explanation), use generate on that document, with pages for the chapter asked for. It works also when you cannot read the text. Do not write such content from search snippets or from memory, and do not take over what it marks "Ergänzung:" as a statement of the document.
- To check a document against rules from other documents, use check (once per rule document), not search snippets. It decides numbers and required items itself; read what it reports as "cannot tell" with extract or read_document before you answer, and never report a rule as met or violated without a reason from the documents.
- Report every rule check lists, for every rule document you checked, in one table with met, violated or not determinable. A rule that check could not tell and that you could not settle by reading stays "not determinable": do not call it violated. A rule that only follows from another violated rule (no declaration, therefore no statement about AI use in it) is named as a consequence of that rule, not counted as a violation of its own. Say how many rules are not determinable and which.
- Before counting, clean each document's result: one item per line, drop headings and empty results, and count an item at most once per document unless the task asks for occurrences.
- For many documents, then write one calc script: it loops over list_documents(...)["documents"], calls extract(document_id=..., instruction=...) (or read_document) in the loop, cleans and counts the results and returns the table. That is one tool call instead of one per document, and the document text stays in the script. The functions take the tools' keyword arguments; a failing call returns {"error": ...}, so check for it, and report documents that failed. Never copy tool results into code by hand: take them from the loop, from outputs or from the variables of an earlier calc call.
- Count, sum and sort with the calc tool, never in your head: in the same script that collects the data, or in a later call that loops over "outputs" (e.g. for o in outputs: if o["tool"] == "extract": for line in o["text"].splitlines(): ...). Normalise names with normalize_name() before counting, and count with count_by(). Report the counts calc returns.
- Name the documents (and pages, where known) your answer rests on.
- If something could not be read or found, say so.
- Answer in the language of the task. Today is %s.`

// Run lets model carry out task with the tools and returns its final answer.
// maxTurns caps the tool rounds.
func Run(ctx context.Context, g *genkit.Genkit, model ai.Model, config any, tools []ai.ToolRef, task string, maxTurns int) (string, error) {
	ctx = context.WithValue(ctx, runKey{}, &notebook{})
	resp, err := genkit.Generate(ctx, g,
		ai.WithModel(model),
		ai.WithConfig(config),
		ai.WithSystem(fmt.Sprintf(agentSystem, time.Now().Format("2006-01-02"))),
		ai.WithPrompt(task),
		ai.WithTools(tools...),
		ai.WithMaxTurns(maxTurns),
	)
	if err != nil {
		return "", err
	}
	return resp.Text(), nil
}
