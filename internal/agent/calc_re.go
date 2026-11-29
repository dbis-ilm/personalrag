package agent

// The re module of calc scripts: the part of Python's re that models use,
// on Go's regexp (RE2: linear time, so no runaway patterns, but no
// lookahead and no backreferences).

import (
	"fmt"
	"regexp"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

// Python's values of the flags.
const (
	reIgnoreCase = 2
	reMultiline  = 8
	reDotAll     = 16
)

var reModule = &starlarkstruct.Module{Name: "re", Members: starlark.StringDict{
	"findall": reFunc("findall"), "search": reFunc("search"), "match": reFunc("match"),
	"fullmatch": reFunc("fullmatch"), "sub": reFunc("sub"), "split": reFunc("split"),
	"compile": starlark.NewBuiltin("compile", reCompile),
	"I":       starlark.MakeInt(reIgnoreCase), "IGNORECASE": starlark.MakeInt(reIgnoreCase),
	"M": starlark.MakeInt(reMultiline), "MULTILINE": starlark.MakeInt(reMultiline),
	"S": starlark.MakeInt(reDotAll), "DOTALL": starlark.MakeInt(reDotAll),
}}

// rePattern is what re.compile returns.
type rePattern struct{ r *regexp.Regexp }

func (p *rePattern) String() string        { return fmt.Sprintf("re.compile(%q)", p.r.String()) }
func (p *rePattern) Type() string          { return "re.Pattern" }
func (p *rePattern) Freeze()               {}
func (p *rePattern) Truth() starlark.Bool  { return true }
func (p *rePattern) Hash() (uint32, error) { return 0, fmt.Errorf("unhashable: re.Pattern") }
func (p *rePattern) AttrNames() []string {
	return []string{"findall", "fullmatch", "match", "search", "split", "sub"}
}
func (p *rePattern) Attr(name string) (starlark.Value, error) {
	switch name {
	case "findall", "search", "match", "fullmatch", "sub", "split":
		return reMethod(p.r, name), nil
	}
	return nil, nil
}

// reMatch is a match, with the methods group, groups, start, end and span.
type reMatch struct {
	r    *regexp.Regexp
	text string
	idx  []int
}

func (m *reMatch) String() string        { return fmt.Sprintf("<re.Match %q>", m.text[m.idx[0]:m.idx[1]]) }
func (m *reMatch) Type() string          { return "re.Match" }
func (m *reMatch) Freeze()               {}
func (m *reMatch) Truth() starlark.Bool  { return true }
func (m *reMatch) Hash() (uint32, error) { return 0, fmt.Errorf("unhashable: re.Match") }
func (m *reMatch) AttrNames() []string   { return []string{"end", "group", "groups", "span", "start"} }
func (m *reMatch) Attr(name string) (starlark.Value, error) {
	switch name {
	case "group", "groups", "start", "end", "span":
		return starlark.NewBuiltin(name, m.call), nil
	}
	return nil, nil
}

// group is the text of group i, or None if it did not take part.
func (m *reMatch) group(i int) starlark.Value {
	if m.idx[2*i] < 0 {
		return starlark.None
	}
	return starlark.String(m.text[m.idx[2*i]:m.idx[2*i+1]])
}

// index resolves a group number or name.
func (m *reMatch) index(v starlark.Value) (int, error) {
	switch v := v.(type) {
	case starlark.Int:
		if n, ok := v.Int64(); ok && n >= 0 && int(n) < len(m.idx)/2 {
			return int(n), nil
		}
	case starlark.String:
		if i := m.r.SubexpIndex(string(v)); i >= 0 {
			return i, nil
		}
	}
	return 0, fmt.Errorf("no such group: %s", v)
}

func (m *reMatch) call(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(kwargs) > 0 {
		return nil, fmt.Errorf("%s: no keyword arguments", b.Name())
	}
	switch b.Name() {
	case "groups":
		out := make([]starlark.Value, 0, len(m.idx)/2-1)
		for i := 1; i < len(m.idx)/2; i++ {
			out = append(out, m.group(i))
		}
		return starlark.Tuple(out), nil
	case "group":
		if len(args) == 0 {
			return m.group(0), nil
		}
		out := make([]starlark.Value, len(args))
		for i, a := range args {
			n, err := m.index(a)
			if err != nil {
				return nil, err
			}
			out[i] = m.group(n)
		}
		if len(out) == 1 {
			return out[0], nil
		}
		return starlark.Tuple(out), nil
	}
	n := 0
	if len(args) == 1 {
		var err error
		if n, err = m.index(args[0]); err != nil {
			return nil, err
		}
	}
	start, end := starlark.MakeInt(len([]rune(m.text[:max(m.idx[2*n], 0)]))), starlark.MakeInt(len([]rune(m.text[:max(m.idx[2*n+1], 0)])))
	switch b.Name() {
	case "start":
		return start, nil
	case "end":
		return end, nil
	}
	return starlark.Tuple{start, end}, nil
}

// compileRe compiles a pattern with Python's flag values.
func compileRe(pattern string, flags int) (*regexp.Regexp, error) {
	prefix := ""
	if flags&reIgnoreCase != 0 {
		prefix += "i"
	}
	if flags&reMultiline != 0 {
		prefix += "m"
	}
	if flags&reDotAll != 0 {
		prefix += "s"
	}
	if prefix != "" {
		pattern = "(?" + prefix + ")" + pattern
	}
	r, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("re: %v (the engine is RE2: no lookahead, lookbehind or backreferences)", err)
	}
	return r, nil
}

func reCompile(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pattern string
	flags := 0
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "pattern", &pattern, "flags?", &flags); err != nil {
		return nil, err
	}
	r, err := compileRe(pattern, flags)
	if err != nil {
		return nil, err
	}
	return &rePattern{r}, nil
}

// reFunc is a function of the module: re.findall(pattern, text, flags=0),
// the pattern being a string or a compiled pattern. It compiles and calls
// the method.
func reFunc(name string) *starlark.Builtin {
	return starlark.NewBuiltin(name, func(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("re.%s: the pattern is missing", name)
		}
		flags := 0
		var rest []starlark.Tuple
		for _, kv := range kwargs {
			if kv[0] == starlark.String("flags") {
				n, ok := starlark.AsInt32(kv[1])
				if ok != nil {
					return nil, fmt.Errorf("re.%s: flags must be a number such as re.I", name)
				}
				flags = n
				continue
			}
			rest = append(rest, kv)
		}
		pos := args[1:]
		// Python's flags may come as the third argument of the matching functions.
		if (name == "findall" || name == "search" || name == "match" || name == "fullmatch") && len(pos) == 2 {
			n, err := starlark.AsInt32(pos[1])
			if err != nil {
				return nil, fmt.Errorf("re.%s: flags must be a number such as re.I", name)
			}
			flags, pos = n, pos[:1]
		}
		var r *regexp.Regexp
		switch p := args[0].(type) {
		case starlark.String:
			var err error
			if r, err = compileRe(string(p), flags); err != nil {
				return nil, err
			}
		case *rePattern:
			r = p.r
		default:
			return nil, fmt.Errorf("re.%s: the pattern is a string, not %s", name, args[0].Type())
		}
		return reMethod(r, name).CallInternal(thread, pos, rest)
	})
}

// reMethod is the operation name on a compiled pattern.
func reMethod(r *regexp.Regexp, name string) *starlark.Builtin {
	return starlark.NewBuiltin(name, func(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		var text string
		var repl starlark.Value
		count := 0
		var err error
		switch name {
		case "sub":
			err = starlark.UnpackArgs("re.sub", args, kwargs, "repl", &repl, "text", &text, "count?", &count)
		case "split":
			err = starlark.UnpackArgs("re.split", args, kwargs, "text", &text, "maxsplit?", &count)
		default:
			err = starlark.UnpackArgs("re."+name, args, kwargs, "text", &text)
		}
		if err != nil {
			return nil, err
		}
		switch name {
		case "search":
			return reFirst(r, text, r.FindStringSubmatchIndex(text)), nil
		case "match":
			return reFirst(r, text, anchored(r, `\A(?:%s)`).FindStringSubmatchIndex(text)), nil
		case "fullmatch":
			return reFirst(r, text, anchored(r, `\A(?:%s)\z`).FindStringSubmatchIndex(text)), nil
		case "findall":
			return reFindall(r, text), nil
		case "split":
			return reSplit(r, text, count), nil
		}
		return reSub(thread, r, repl, text, count)
	})
}

// anchored returns r tied to the start (and end) of the text; the flags of
// r are part of its source.
func anchored(r *regexp.Regexp, format string) *regexp.Regexp {
	return regexp.MustCompile(fmt.Sprintf(format, r.String()))
}

func reFirst(r *regexp.Regexp, text string, idx []int) starlark.Value {
	if idx == nil {
		return starlark.None
	}
	return &reMatch{r: r, text: text, idx: idx}
}

// reFindall follows Python: the matches, or with one group that group, or
// with several groups tuples of them.
func reFindall(r *regexp.Regexp, text string) starlark.Value {
	var out []starlark.Value
	for _, idx := range r.FindAllStringSubmatchIndex(text, -1) {
		m := &reMatch{r: r, text: text, idx: idx}
		switch groups := len(idx)/2 - 1; {
		case groups == 0:
			out = append(out, m.group(0))
		case groups == 1:
			out = append(out, orEmpty(m.group(1)))
		default:
			t := make(starlark.Tuple, groups)
			for i := range t {
				t[i] = orEmpty(m.group(i + 1))
			}
			out = append(out, t)
		}
	}
	return starlark.NewList(out)
}

// orEmpty is what findall shows for a group that did not take part.
func orEmpty(v starlark.Value) starlark.Value {
	if v == starlark.None {
		return starlark.String("")
	}
	return v
}

func reSplit(r *regexp.Regexp, text string, maxsplit int) starlark.Value {
	n := -1
	if maxsplit > 0 {
		n = maxsplit + 1
	}
	parts := r.Split(text, n)
	out := make([]starlark.Value, len(parts))
	for i, p := range parts {
		out[i] = starlark.String(p)
	}
	return starlark.NewList(out)
}

var replEscape = regexp.MustCompile(`\\g<(\w+)>|\\(\d+)|\$`)

// goTemplate turns Python's replacement (\1, \g<name>) into Go's (${1}).
func goTemplate(repl string) string {
	return replEscape.ReplaceAllStringFunc(repl, func(s string) string {
		switch {
		case s == "$":
			return "$$"
		case strings.HasPrefix(s, `\g<`):
			return "${" + s[3:len(s)-1] + "}"
		}
		return "${" + s[1:] + "}"
	})
}

// reSub replaces the matches by a string (with \1 for groups) or by what a
// function returns for each match; count 0 means all.
func reSub(thread *starlark.Thread, r *regexp.Regexp, repl starlark.Value, text string, count int) (starlark.Value, error) {
	var b strings.Builder
	last := 0
	for n, idx := range r.FindAllStringSubmatchIndex(text, -1) {
		if count > 0 && n >= count {
			break
		}
		b.WriteString(text[last:idx[0]])
		switch repl := repl.(type) {
		case starlark.String:
			b.Write(r.ExpandString(nil, goTemplate(string(repl)), text, idx))
		case starlark.Callable:
			v, err := starlark.Call(thread, repl, starlark.Tuple{&reMatch{r: r, text: text, idx: idx}}, nil)
			if err != nil {
				return nil, err
			}
			s, ok := v.(starlark.String)
			if !ok {
				return nil, fmt.Errorf("re.sub: the function must return a string, not %s", v.Type())
			}
			b.WriteString(string(s))
		default:
			return nil, fmt.Errorf("re.sub: repl is a string or a function, not %s", repl.Type())
		}
		last = idx[1]
	}
	b.WriteString(text[last:])
	return starlark.String(b.String()), nil
}
