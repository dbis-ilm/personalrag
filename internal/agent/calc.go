package agent

// The calc tool: Starlark for exact counting and tables, with the earlier
// tool results, the document tools and a few helpers at hand.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/firebase/genkit/go/ai"
	starjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

type CalcIn struct {
	Code string `json:"code" jsonschema:"Starlark code; assign the answer to 'result' or print() it"`
}

type CalcOut struct {
	Output string `json:"output,omitempty"`
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
	Line   string `json:"line,omitempty" jsonschema:"the line of the code the error points to"`
	Hint   string `json:"hint,omitempty" jsonschema:"how to fix a common mistake"`
}

// scriptToolNames are the document tools a calc script can call, as
// Starlark functions with the same names.
func (s *Server) scriptToolNames() []string {
	return slices.Sorted(maps.Keys(s.scriptTools(context.Background())))
}

// scriptTools returns the document tools as Starlark functions bound to
// ctx. They go through callTool, so sharing checks, the text-local mode,
// the access log and the step events apply as for a call by the model.
func (s *Server) scriptTools(ctx context.Context) starlark.StringDict {
	d := starlark.StringDict{
		"list_collections": builtin(ctx, s, "list_collections", s.listCollections),
		"list_documents":   builtin(ctx, s, "list_documents", s.listDocuments),
		"search_documents": builtin(ctx, s, "search_documents", s.searchDocuments),
		"extract":          builtin(ctx, s, "extract", s.extract),
		"generate":         builtin(ctx, s, "generate", s.generate),
		"query_document":   builtin(ctx, s, "query_document", s.queryDocument),
		"check":            builtin(ctx, s, "check", s.check),
	}
	if !s.noText {
		d["read_document"] = builtin(ctx, s, "read_document", s.readDocument)
	}
	return d
}

// builtin makes a tool callable from Starlark with keyword arguments named
// like the tool's parameters. A call that fails (a document that cannot be
// read) returns {"error": ...} so a loop over many documents goes on; wrong
// arguments and a cancelled run end the script.
func builtin[In, Out any](ctx context.Context, s *Server, name string, fn toolFunc[In, Out]) *starlark.Builtin {
	call := func(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if len(args) > 0 {
			return nil, fmt.Errorf("%s: pass keyword arguments, e.g. %s(document_id=1)", name, name)
		}
		in, err := decodeArgs[In](thread, kwargs)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out, err := callTool(ctx, s, name, fn, in)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return starlarkValue(thread, map[string]string{"error": err.Error()})
		}
		return starlarkValue(thread, out)
	}
	return starlark.NewBuiltin(name, call)
}

// decodeArgs turns keyword arguments into a tool's input through JSON, so
// the parameter names and types are the tool's own; an unknown name is an
// error.
func decodeArgs[In any](thread *starlark.Thread, kwargs []starlark.Tuple) (In, error) {
	var in In
	dict := starlark.NewDict(len(kwargs))
	for _, kv := range kwargs {
		if err := dict.SetKey(kv[0], kv[1]); err != nil {
			return in, err
		}
	}
	enc, err := starlark.Call(thread, starjson.Module.Members["encode"], starlark.Tuple{dict}, nil)
	if err != nil {
		return in, err
	}
	dec := json.NewDecoder(strings.NewReader(string(enc.(starlark.String))))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return in, err
	}
	return in, nil
}

// starlarkValue converts a Go value to Starlark through JSON.
func starlarkValue(thread *starlark.Thread, v any) (starlark.Value, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return starlark.Call(thread, starjson.Module.Members["decode"], starlark.Tuple{starlark.String(b)}, nil)
}

// calc runs Starlark with a step limit and no access to files, network or
// the clock, and with the document tools as functions. Errors are returned
// as output, so the model can fix its code instead of the loop failing.
func (s *Server) calc(tc *ai.ToolContext, in CalcIn) (CalcOut, error) {
	started := time.Now()
	out, err := s.runCalc(tc, in)
	if report, ok := tc.Context.Value(stepKey{}).(func(Step)); ok {
		report(calcStep(in, out, time.Since(started)))
	}
	return out, err
}

// calcStep describes a calc call for the step list: the code (shortened),
// and the result, or the last line of the error, which holds its message.
func calcStep(in CalcIn, out CalcOut, took time.Duration) Step {
	code := in.Code
	if r := []rune(code); len(r) > 300 {
		code = string(r[:300]) + "…"
	}
	input, _ := json.Marshal(CalcIn{Code: code})
	st := Step{Tool: "calc", Input: string(input), Took: took}
	if out.Error != "" {
		lines := strings.Split(strings.TrimSpace(out.Error), "\n")
		st.Error = strings.TrimSpace(lines[len(lines)-1])
		if out.Line != "" {
			st.Error += " ← " + out.Line
		}
		return st
	}
	st.Summary = strings.Join(strings.Fields(firstNonEmpty(out.Result, out.Output)), " ")
	if r := []rune(st.Summary); len(r) > 120 {
		st.Summary = string(r[:120]) + "…"
	}
	return st
}

func (s *Server) runCalc(tc *ai.ToolContext, in CalcIn) (CalcOut, error) {
	var out strings.Builder
	thread := &starlark.Thread{
		Name:  "calc",
		Print: func(_ *starlark.Thread, msg string) { out.WriteString(msg + "\n") },
	}
	thread.SetMaxExecutionSteps(10_000_000)
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-tc.Context.Done():
			thread.Cancel("cancelled")
		case <-finished:
		}
	}()
	outputs, state := starlark.NewList(nil), starlark.NewDict(0)
	predeclared := starlark.StringDict{}
	nb, hasRun := tc.Context.Value(runKey{}).(*notebook)
	if hasRun {
		nb.calcMu.Lock()
		defer nb.calcMu.Unlock()
		if nb.state == nil {
			nb.state = state
		}
		outputs, state = nb.list(), nb.state
		for name, v := range nb.vars {
			predeclared[name] = v
		}
	}
	// The tools and helpers win over a variable of the same name.
	builtins := s.scriptTools(tc.Context)
	for name, v := range scriptLib() {
		builtins[name] = v
	}
	builtins["outputs"] = outputs
	builtins["state"] = state
	for name, v := range builtins {
		predeclared[name] = v
	}
	opts := &syntax.FileOptions{Set: true, While: true, TopLevelControl: true, GlobalReassign: true, Recursion: true}
	globals, err := starlark.ExecFileOptions(opts, thread, "calc.star", dropImports(in.Code), predeclared)
	res := CalcOut{Output: strings.TrimSpace(out.String())}
	if err != nil {
		var ee *starlark.EvalError
		if errors.As(err, &ee) {
			res.Error = ee.Backtrace()
		} else {
			res.Error = err.Error()
		}
		res.Line = errorLine(in.Code, res.Error)
		res.Hint = errorHint(res.Error, res.Line)
		return res, nil
	}
	if hasRun {
		if nb.vars == nil {
			nb.vars = starlark.StringDict{}
		}
		for name, v := range globals {
			if _, tool := builtins[name]; !tool && !strings.HasPrefix(name, "_") {
				nb.vars[name] = v
			}
		}
	}
	if v, ok := globals["result"]; ok {
		res.Result = v.String()
	}
	if len(res.Result) > 20000 {
		res.Result = res.Result[:20000] + " …"
	}
	return res, nil
}

var errorPosition = regexp.MustCompile(`calc\.star:(\d+):\d+`)

// errorLine returns the line of code an error message points to (the last
// position of a backtrace is the innermost), as "line N: text", shortened.
func errorLine(code, errText string) string {
	m := errorPosition.FindAllStringSubmatch(errText, -1)
	if len(m) == 0 {
		return ""
	}
	n, _ := strconv.Atoi(m[len(m)-1][1])
	lines := strings.Split(code, "\n")
	if n < 1 || n > len(lines) {
		return ""
	}
	text := strings.TrimSpace(lines[n-1])
	if r := []rune(text); len(r) > 160 {
		text = string(r[:160]) + "…"
	}
	return fmt.Sprintf("line %d: %s", n, text)
}

var (
	fString       = regexp.MustCompile(`(^|[^A-Za-z0-9_])[fF]["']`)
	importing     = regexp.MustCompile(`^\s*(import|from)\s`)
	isOp          = regexp.MustCompile(`\bis\s+(not\s+)?\w`)
	introspection = regexp.MustCompile(`undefined: (isinstance|hasattr|getattr|setattr|callable)\b`)
	linePrefix    = regexp.MustCompile(`^line \d+: `)
)

// errorHint explains the mistakes models make most in calc scripts, from
// Python habits: f-strings, imports, `is None`, a quote inside a string that
// ends it early, names from an earlier call, changing a value in place.
func errorHint(errText, line string) string {
	switch {
	case fString.MatchString(line):
		return `Starlark has no f-strings. Build the text with "text %s" % value, "text {}".format(value) or "text " + str(value).`
	case importing.MatchString(linePrefix.ReplaceAllString(line, "")):
		return `Starlark has no import. json, math, re (findall, search, match, sub, split), time and the helpers (count_by, normalize_name, table) are there already; count_by(items) counts for you, or use a dict: counts[k] = counts.get(k, 0) + 1.`
	case strings.Contains(errText, "has no .sort"):
		return `A list has no sort method. Use sorted(xs) or sorted(xs, key=lambda x: x["id"]), which returns a new list.`
	case strings.Contains(errText, "got for,"):
		return `Starlark has no generator expressions. Put the comprehension in brackets: all([f(x) for x in xs]), sum([x["n"] for x in rows]).`
	case strings.Contains(errText, "does not associate"):
		return `Starlark has no chained comparison: write (a <= b) and (b <= c).`
	case introspection.MatchString(errText):
		return `There is no isinstance, hasattr or getattr. type(x) returns a string: type(x) == "dict", "list", "string", "int"; test a key with "k" in d.`
	case strings.Contains(errText, "got is,") || (strings.Contains(errText, "want ':'") && isOp.MatchString(line)):
		return `Starlark has no "is": write x == None, x != None, or just "if x:".`
	case strings.Contains(errText, "frozen"):
		return `What an earlier call or a tool result left is read-only. Build a new value (xs = xs + [x], d2 = dict(d)) or keep what you change in the dict state.`
	case strings.Contains(errText, "undefined:"):
		return `That name is not defined: not in this call, and not by an earlier call that ended without an error. Results of earlier tool calls are in outputs, the last answer is in result.`
	case strings.Contains(errText, "want ','") || strings.Contains(errText, "want ')'"):
		return `A quote inside a string ends it. Escape it with a backslash, use the other kind of quote for the string, or leave the quotes out; also check for a missing comma.`
	}
	return ""
}

var (
	importLine = regexp.MustCompile(`(?m)^([ \t]*)import[ \t]+(\w+(?:[ \t]*,[ \t]*\w+)*)(?:[ \t]+as[ \t]+(\w+))?[ \t]*$`)
	fromLine   = regexp.MustCompile(`(?m)^([ \t]*)from[ \t]+(\w+)[ \t]+import[ \t]+(\w+(?:[ \t]*,[ \t]*\w+)*)[ \t]*$`)
)

// dropImports makes "import re" and "from math import floor" work for the
// modules that are there already (models write them out of habit): the line
// becomes a no-op or an assignment, so line numbers stay. Any other import
// is left to fail with its hint.
func dropImports(code string) string {
	provided := func(m string) bool { return m == "json" || m == "math" || m == "re" || m == "time" }
	code = importLine.ReplaceAllStringFunc(code, func(line string) string {
		m := importLine.FindStringSubmatch(line)
		names := strings.Split(strings.ReplaceAll(m[2], " ", ""), ",")
		for _, n := range names {
			if !provided(n) {
				return line
			}
		}
		if m[3] != "" && len(names) == 1 && m[3] != names[0] {
			return m[1] + m[3] + " = " + names[0]
		}
		return m[1] + "pass"
	})
	return fromLine.ReplaceAllStringFunc(code, func(line string) string {
		m := fromLine.FindStringSubmatch(line)
		if !provided(m[2]) {
			return line
		}
		var assigns []string
		for _, name := range strings.Split(m[3], ",") {
			name = strings.TrimSpace(name)
			assigns = append(assigns, name+" = "+m[2]+"."+name)
		}
		return m[1] + strings.Join(assigns, "; ")
	})
}
