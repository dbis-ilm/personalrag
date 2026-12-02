package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/firebase/genkit/go/ai"

	"github.com/dbis-ilm/personalrag/internal/rag"
)

func TestCalc(t *testing.T) {
	tc := &ai.ToolContext{Context: context.Background()}
	run := func(code string) CalcOut {
		t.Helper()
		out, err := (&Server{}).calc(tc, CalcIn{Code: code})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	out := run(`
lists = [["Anna", "Carl"], ["Anna"], ["Eva", "Anna"]]
counts = {}
for l in lists:
    for n in l:
        counts[n] = counts.get(n, 0) + 1
for n, c in sorted(counts.items(), key=lambda kv: -kv[1]):
    print(n, c)
result = counts["Anna"]
`)
	if out.Result != "3" || !strings.HasPrefix(out.Output, "Anna 3") || out.Error != "" {
		t.Fatalf("counting: %+v", out)
	}
	if out := run(`result = json.decode('{"a": [1, 2, 3]}')["a"][2]`); out.Result != "3" {
		t.Fatalf("json: %+v", out)
	}
	if out := run("result = (1 +"); out.Error == "" {
		t.Fatal("syntax error not reported")
	}
	if out := run("x = 0\nwhile True:\n    x += 1"); !strings.Contains(out.Error, "too many steps") {
		t.Fatalf("endless loop not stopped: %+v", out)
	}
	if out := run(`result = open("/etc/passwd")`); !strings.Contains(out.Error, "undefined") {
		t.Fatalf("file access should not exist: %+v", out)
	}
}

// calc sees earlier tool results as `outputs`, so counting needs no
// retyping.
func TestCalcOutputs(t *testing.T) {
	nb := &notebook{}
	nb.add("extract", map[string]any{"document_id": 1}, 1, "protokoll-01.md", "- Anna Berger\n- Carl Dietrich", nil)
	nb.add("extract", map[string]any{"document_id": 2}, 2, "protokoll-02.md", "Anna Berger\nEva Fischer", nil)
	nb.add("list_documents", struct{}{}, 0, "", `{"documents":[]}`, nil)
	tc := &ai.ToolContext{Context: context.WithValue(context.Background(), runKey{}, nb)}
	out, err := (&Server{}).calc(tc, CalcIn{Code: `
counts = {}
for o in outputs:
    if o["tool"] != "extract":
        continue
    for line in o["text"].splitlines():
        name = line.strip().lstrip("- ").strip()
        if name:
            counts[name] = counts.get(name, 0) + 1
result = counts
`})
	if err != nil || out.Error != "" {
		t.Fatalf("calc: %+v, %v", out, err)
	}
	if out.Result != `{"Anna Berger": 2, "Carl Dietrich": 1, "Eva Fischer": 1}` {
		t.Fatalf("counts from outputs: %s", out.Result)
	}
	if out, _ := (&Server{}).calc(tc, CalcIn{Code: `outputs.append(1)`}); !strings.Contains(out.Error, "frozen") {
		t.Errorf("outputs should be read-only: %+v", out)
	}
}

func TestResultText(t *testing.T) {
	id, doc, text := resultText(ExtractOut{Document: DocumentOut{ID: 7, Name: "a.md"}, Parts: []ExtractPart{{Result: "x"}, {Result: rag.NothingFound}, {Result: "y"}}})
	if id != 7 || doc != "a.md" || text != "x\ny" {
		t.Fatalf("extract: %d %q %q", id, doc, text)
	}
	if _, _, text := resultText(map[string]int{"n": 1}); text != `{"n":1}` {
		t.Fatalf("json: %q", text)
	}
}

// calc scripts call the document tools as functions, so one script covers
// every document; a failing call is a value, not the end of the script.
func TestCalcScriptTools(t *testing.T) {
	f := setup(t)
	nb := &notebook{}
	var steps []Step
	ctx := context.WithValue(context.Background(), runKey{}, nb)
	ctx = WithSteps(ctx, func(s Step) { steps = append(steps, s) })
	tc := &ai.ToolContext{Context: ctx}
	server := f.srv.InApp()

	out, err := server.calc(tc, CalcIn{Code: `
counts = {}
for d in list_documents(collection_id="protokolle")["documents"]:
    r = extract(document_id=d["id"], instruction="Anwesend")
    if "error" in r:
        continue
    for part in r["parts"]:
        for name in part["result"].split(","):
            name = name.strip()
            if name and name != "(nothing found)":
                counts[name] = counts.get(name, 0) + 1
bad = extract(document_id=999999, instruction="x")
result = [counts["Anna Berg"], "error" in bad]
`})
	if err != nil || out.Error != "" {
		t.Fatalf("calc: %+v, %v", out, err)
	}
	if out.Result != "[3, True]" {
		t.Fatalf("result = %s", out.Result)
	}
	// 1 list, 3 extracts and the failing one, each a step and a notebook
	// entry; then the calc call itself with the result.
	if len(steps) != 6 || steps[0].Tool != "list_documents" || steps[4].Error == "" || steps[5].Tool != "calc" || steps[5].Summary != "[3, True]" {
		t.Fatalf("steps: %+v", steps)
	}
	if !strings.Contains(steps[5].Input, "list_documents") {
		t.Fatalf("the step shows the code: %q", steps[5].Input)
	}
	if n := nb.list().Len(); n != 4 {
		t.Fatalf("notebook has %d entries, want 4", n)
	}

	if out, _ := server.calc(tc, CalcIn{Code: `extract(1, "x")`}); !strings.Contains(out.Error, "keyword arguments") {
		t.Errorf("positional arguments: %+v", out)
	}
	if out, _ := server.calc(tc, CalcIn{Code: `list_documents(colection_id="x")`}); !strings.Contains(out.Error, "unknown field") {
		t.Errorf("typo in argument name: %+v", out)
	}
}

// With "document text stays on this computer" a script gets no read_document.
func TestCalcScriptToolsTextLocal(t *testing.T) {
	f := setup(t)
	tc := &ai.ToolContext{Context: context.Background()}
	out, _ := f.srv.InApp().TextLocal().calc(tc, CalcIn{Code: `read_document(document_id=1)`})
	if !strings.Contains(out.Error, "undefined") {
		t.Fatalf("read_document should not exist: %+v", out)
	}
}

// state carries values from one calc call to the next, functions included.
func TestCalcState(t *testing.T) {
	nb := &notebook{}
	tc := &ai.ToolContext{Context: context.WithValue(context.Background(), runKey{}, nb)}
	run := func(code string) CalcOut {
		t.Helper()
		out, err := (&Server{}).calc(tc, CalcIn{Code: code})
		if err != nil || out.Error != "" {
			t.Fatalf("calc: %+v, %v", out, err)
		}
		return out
	}
	run(`
def twice(x):
    return 2 * x
state["twice"] = twice
state["rows"] = [1, 2, 3]
`)
	if out := run(`result = [state["twice"](x) for x in state["rows"]]`); out.Result != "[2, 4, 6]" {
		t.Fatalf("state across calls: %+v", out)
	}
	// A value the script also held in a variable is frozen with the
	// script's globals; a new value replaces it.
	run(`
rows = [1]
state["held"] = rows
`)
	if out, _ := (&Server{}).calc(tc, CalcIn{Code: `state["held"].append(2)`}); !strings.Contains(out.Error, "frozen") {
		t.Fatalf("a value held in a variable should be read-only: %+v", out)
	}
	if out := run(`state["held"] = state["held"] + [2]
result = len(state["held"])`); out.Result != "2" {
		t.Fatalf("replacing a stored value: %+v", out)
	}
	// A fresh run has its own state.
	tc2 := &ai.ToolContext{Context: context.WithValue(context.Background(), runKey{}, &notebook{})}
	if out, _ := (&Server{}).calc(tc2, CalcIn{Code: `result = len(state)`}); out.Result != "0" {
		t.Fatalf("state leaked into another run: %+v", out)
	}
}

func TestCalcLib(t *testing.T) {
	tc := &ai.ToolContext{Context: context.Background()}
	run := func(code string) CalcOut {
		t.Helper()
		out, err := (&Server{}).calc(tc, CalcIn{Code: code})
		if err != nil || out.Error != "" {
			t.Fatalf("calc: %+v, %v", out, err)
		}
		return out
	}
	if out := run(`result = [normalize_name(x) for x in ["- Anna  Berg", "* Carl Dorn,", "2. Eva Fuchs", "  Anna Berg "]]`); out.Result != `["Anna Berg", "Carl Dorn", "Eva Fuchs", "Anna Berg"]` {
		t.Fatalf("normalize_name: %+v", out)
	}
	if out := run(`result = count_by(["b", "a", "b", "c", "a", "b"])`); out.Result != `{"b": 3, "a": 2, "c": 1}` {
		t.Fatalf("count_by: %+v", out)
	}
	if out := run(`result = count_by([{"n": "x"}, {"n": "y"}, {"n": "x"}], key=lambda r: r["n"])`); out.Result != `{"x": 2, "y": 1}` {
		t.Fatalf("count_by key: %+v", out)
	}
	if out := run(`result = table([{"Name": "Anna", "n": 3}, {"Name": "Carl|X", "n": 1}])`); out.Result != "\"| Name | n |\\n| --- | --- |\\n| Anna | 3 |\\n| Carl\\\\|X | 1 |\\n\"" {
		t.Fatalf("table markdown: %q", out.Result)
	}
	if out := run(`result = table([["Anna", 3], ["Carl, Jr.", 1]], columns=["Name", "n"], format="csv")`); out.Result != "\"Name,n\\nAnna,3\\n\\\"Carl, Jr.\\\",1\\n\"" {
		t.Fatalf("table csv: %q", out.Result)
	}
	if out := run(`result = math.floor(2.7) + time.parse_time("2026-05-03", format="2006-01-02").year`); out.Result != "2028" {
		t.Fatalf("math/time: %+v", out)
	}
	if out, _ := (&Server{}).calc(tc, CalcIn{Code: `result = time.now()`}); out.Error == "" {
		t.Errorf("time.now should not exist")
	}
	if out, _ := (&Server{}).calc(tc, CalcIn{Code: `table([["a"]])`}); !strings.Contains(out.Error, "columns") {
		t.Errorf("list rows without columns: %+v", out)
	}
}

// The tools a script can call are the ones its description names.
func TestScriptToolNames(t *testing.T) {
	s := &Server{}
	if got := strings.Join(s.scriptToolNames(), ","); got != "check,extract,generate,list_collections,list_documents,query_document,read_document,search_documents" {
		t.Fatalf("names: %s", got)
	}
	if got := strings.Join(s.TextLocal().scriptToolNames(), ","); strings.Contains(got, "read_document") {
		t.Fatalf("text-local script tools include read_document: %s", got)
	}
}

// A calc call is a step in the list, with the message of its error.
func TestCalcStep(t *testing.T) {
	var steps []Step
	ctx := WithSteps(context.Background(), func(s Step) { steps = append(steps, s) })
	tc := &ai.ToolContext{Context: ctx}
	(&Server{}).calc(tc, CalcIn{Code: "x = 1\nresult = undefined_name"})
	(&Server{}).calc(tc, CalcIn{Code: "print('a')\nprint('b')"})
	if len(steps) != 2 || steps[0].Tool != "calc" || !strings.Contains(steps[0].Error, "undefined_name") || strings.Contains(steps[0].Error, "\n") {
		t.Fatalf("error step: %+v", steps)
	}
	if steps[1].Error != "" || steps[1].Summary != "a b" {
		t.Fatalf("output step: %+v", steps[1])
	}
}

// A syntax error comes back with the line it is in, for the model and for
// the step list.
func TestCalcErrorLine(t *testing.T) {
	var steps []Step
	ctx := WithSteps(context.Background(), func(s Step) { steps = append(steps, s) })
	tc := &ai.ToolContext{Context: ctx}
	code := "names = []\nr = extract(document_id=1, instruction=\"Namen unter \"Anwesend\" \")\nresult = r"
	out, _ := (&Server{}).calc(tc, CalcIn{Code: code})
	if out.Error == "" || !strings.HasPrefix(out.Line, "line 2: r = extract(") {
		t.Fatalf("syntax error: %+v", out)
	}
	if len(steps) != 1 || !strings.Contains(steps[0].Error, "← line 2: r = extract(") {
		t.Fatalf("step: %+v", steps)
	}
	// A runtime error in a later line points there, not at the top level.
	out, _ = (&Server{}).calc(tc, CalcIn{Code: "def f(x):\n    return x + 'a'\nresult = f(1)"})
	if !strings.HasPrefix(out.Line, "line 2: return x +") {
		t.Fatalf("runtime error: %+v", out)
	}
}

func TestCalcHints(t *testing.T) {
	tc := &ai.ToolContext{Context: context.Background()}
	// What the benchmark showed, one case each.
	for _, c := range []struct{ name, code, hint string }{
		{"f-string", "did = 1\nprint(f\"Fehler bei {did}\")", "no f-strings"},
		{"quote in a string", "r = extract(document_id=1, instruction=\"Namen unter „Teilnehmer:\" bis Gäste\")", "A quote inside a string"},
		{"import", "x = 1\nfrom collections import defaultdict", "no import"},
		{"is None", "x = None\nif x is None:\n    pass", `no "is"`},
		{"unknown name", "y = vorher", "not defined"},
	} {
		out, _ := (&Server{}).calc(tc, CalcIn{Code: c.code})
		if out.Error == "" || !strings.Contains(out.Hint, c.hint) || (c.hint != "" && out.Line == "") {
			t.Errorf("%s: %+v", c.name, out)
		}
	}
	if out, _ := (&Server{}).calc(tc, CalcIn{Code: "result = 1 +"}); out.Error == "" || out.Hint != "" {
		t.Errorf("other errors get no hint: %+v", out)
	}
}

// Variables, functions and the last result last through the run, as in a
// notebook; a failed call leaves nothing behind, and a tool or helper is
// not shadowed.
func TestCalcVariablesLast(t *testing.T) {
	nb := &notebook{}
	tc := &ai.ToolContext{Context: context.WithValue(context.Background(), runKey{}, nb)}
	call := func(code string) CalcOut {
		out, _ := (&Server{}).calc(tc, CalcIn{Code: code})
		return out
	}
	if out := call("xs = [1, 2]\ndef double(x):\n    return 2 * x\nresult = len(xs)"); out.Error != "" {
		t.Fatal(out)
	}
	if out := call("result = [double(x) for x in xs] + [result]"); out.Result != "[2, 4, 2]" {
		t.Fatalf("variables, function and result of the call before: %+v", out)
	}
	if out := call("xs = xs + [3]\nresult = len(xs)"); out.Result != "3" {
		t.Fatalf("building a new value: %+v", out)
	}
	if out := call("xs.append(9)"); !strings.Contains(out.Error, "frozen") || !strings.Contains(out.Hint, "read-only") {
		t.Fatalf("changing in place: %+v", out)
	}
	if out := call("zs = 1\nresult = undefined_name"); out.Error == "" {
		t.Fatal("expected an error")
	}
	if out := call("result = zs"); !strings.Contains(out.Error, "undefined") {
		t.Fatalf("a failed call left a variable behind: %+v", out)
	}
	call("count_by = 5\ntable = 6")
	if out := call(`result = count_by(["a", "a"])`); out.Result != `{"a": 2}` {
		t.Fatalf("a helper is shadowed by a variable: %+v", out)
	}
	if out, _ := (&Server{}).calc(&ai.ToolContext{Context: context.WithValue(context.Background(), runKey{}, &notebook{})}, CalcIn{Code: "result = xs"}); !strings.Contains(out.Error, "undefined") {
		t.Fatalf("variables leaked into another run: %+v", out)
	}
}

// re follows Python where models use it, on RE2.
func TestCalcRe(t *testing.T) {
	tc := &ai.ToolContext{Context: context.Background()}
	run := func(code string) CalcOut {
		t.Helper()
		out, _ := (&Server{}).calc(tc, CalcIn{Code: code})
		if out.Error != "" {
			t.Fatalf("%s\n%+v", code, out)
		}
		return out
	}
	for _, c := range []struct{ code, want string }{
		{`result = re.findall(r"\d+", "a1 b22 c333")`, `["1", "22", "333"]`},
		{`result = re.findall(r"(\w+): (\d+)", "a: 1, b: 2")`, `[("a", "1"), ("b", "2")]`},
		{`result = re.findall(r"n=(\d+)", "n=5 n=6")`, `["5", "6"]`},
		{`result = re.findall("anwesend", "Anwesend ANWESEND", flags=re.I)`, `["Anwesend", "ANWESEND"]`},
		{`result = re.findall("anwesend", "Anwesend", re.IGNORECASE)`, `["Anwesend"]`},
		{`m = re.search(r"(?P<first>\w+) (\w+)", "  Anna Berg ")
result = [m.group(), m.group(1), m.group("first"), m.group(0, 2), m.groups(), m.start(), m.end(), m.span()]`, `["Anna Berg", "Anna", "Anna", ("Anna Berg", "Berg"), ("Anna", "Berg"), 2, 11, (2, 11)]`},
		{`result = re.search("x", "abc")`, `None`},
		{`result = [re.match("ab", "abc") != None, re.match("bc", "abc"), re.fullmatch("abc", "abc") != None, re.fullmatch("ab", "abc")]`, `[True, None, True, None]`},
		{`result = re.sub(r"(\w+), (\w+)", r"\2 \1", "Berg, Anna")`, `"Anna Berg"`},
		{`result = re.sub(r"\s+", " ", "a   b \n c")`, `"a b c"`},
		{`result = re.sub("a", "$x", "aa", count=1)`, `"$xa"`},
		{`result = re.sub(r"\d", lambda m: str(int(m.group()) * 2), "a1b2")`, `"a2b4"`},
		{`result = re.split(r"[,;]\s*", "a, b;c")`, `["a", "b", "c"]`},
		{`result = re.split(",", "a,b,c", 1)`, `["a", "b,c"]`},
		{`p = re.compile(r"^- (.+)$", re.M)
result = p.findall("- Anna\n- Carl")`, `["Anna", "Carl"]`},
		{`result = re.compile("a+").sub("-", "caab")`, `"c-b"`},
		{`result = re.search("b", "äöb").start()`, `2`},
	} {
		if got := run(c.code).Result; got != c.want {
			t.Errorf("%s\n got  %s\n want %s", c.code, got, c.want)
		}
	}
	for _, c := range []struct{ code, want string }{
		{`re.findall("(?=a)", "a")`, "RE2"},
		{`re.findall("a")`, "missing"},
		{`re.search("a", "a").group(3)`, "no such group"},
		{`re.findall(1, "a")`, "pattern is a string"},
	} {
		if out, _ := (&Server{}).calc(tc, CalcIn{Code: c.code}); !strings.Contains(out.Error, c.want) {
			t.Errorf("%s: %+v, want an error with %q", c.code, out, c.want)
		}
	}
}

// outputs has the structure models guess: the arguments as a dict, the
// document id, the whole result.
func TestCalcOutputsStructure(t *testing.T) {
	nb := &notebook{}
	in := ExtractIn{DocumentID: 7, Instruction: "Namen", Pages: "1"}
	out := ExtractOut{Document: DocumentOut{ID: 7, Name: "p.pdf"}, Found: true, Parts: []ExtractPart{{Part: 1, Of: 1, Result: "Anna\nCarl"}}}
	id, doc, text := resultText(out)
	nb.add("extract", in, id, doc, text, out)
	tc := &ai.ToolContext{Context: context.WithValue(context.Background(), runKey{}, nb)}
	o, _ := (&Server{}).calc(tc, CalcIn{Code: `
e = outputs[0]
result = [e["input"]["document_id"], e["input"]["pages"], e["document_id"], e["document"], e["text"].splitlines(), e["result"]["parts"][0]["result"], e["result"]["found"]]
`})
	if o.Error != "" || o.Result != `[7, "1", 7, "p.pdf", ["Anna", "Carl"], "Anna\nCarl", True]` {
		t.Fatalf("outputs: %+v", o)
	}
}

// "import re" and the like are habits; for what is there already they do
// nothing, anything else still fails with a hint.
func TestCalcImports(t *testing.T) {
	tc := &ai.ToolContext{Context: context.Background()}
	run := func(code string) CalcOut {
		out, _ := (&Server{}).calc(tc, CalcIn{Code: code})
		return out
	}
	if out := run("import re\nimport json, math\nresult = re.findall(r\"\\d\", \"a1b2\")"); out.Result != `["1", "2"]` || out.Error != "" {
		t.Fatalf("import of a provided module: %+v", out)
	}
	if out := run("import re\nimport math as m\nfrom math import floor, sqrt\ndef f(x):\n    import json\n    return floor(m.sqrt(x))\nresult = [f(17), re.search('a', 'a') != None]"); out.Result != "[4, True]" {
		t.Fatalf("alias, from-import and import in a function: %+v", out)
	}
	if out := run("x = 1\nfrom collections import defaultdict"); out.Error == "" || !strings.Contains(out.Hint, "no import") || !strings.HasPrefix(out.Line, "line 2:") {
		t.Fatalf("other imports: %+v", out)
	}
}

func TestCalcMoreHints(t *testing.T) {
	tc := &ai.ToolContext{Context: context.Background()}
	for code, want := range map[string]string{
		"result = 1 <= 2 <= 3":                       "chained comparison",
		"result = isinstance({}, dict)":              `type(x) == "dict"`,
		"result = hasattr({}, 'x') or callable(len)": "no isinstance",
	} {
		if out, _ := (&Server{}).calc(tc, CalcIn{Code: code}); !strings.Contains(out.Hint, want) {
			t.Errorf("%s: %+v, want a hint with %q", code, out, want)
		}
	}
}
