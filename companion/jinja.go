package main

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// A Jinja/Inja-style template engine, so ViceNet prompts, triggers and actions read like SkyrimNet's:
//   {{ decnpc(npc.UUID).name }}   {% if player.wanted > 0 %}...{% elif %}...{% else %}...{% endif %}
//   {% for e in get_recent_events(npc.UUID, 5) %}{{ loop.index }}. {{ e.text }}{% endfor %}
//   {% set x = "a" %}   {# comment #}   {{- trims -}}   {{ name | upper }}   {% include "submodule" %}
// Functions are the decorator registry (decorators.go) plus the usual helpers (length, join, at...).
// trim_blocks and lstrip_blocks are on, so block tags on their own line leave no blank lines.

type jNode interface{}

type jText struct{ s string }
type jOut struct{ e jExpr }
type jIf struct {
	conds  []jExpr
	bodies [][]jNode
	els    []jNode
}
type jFor struct {
	k, v string
	iter jExpr
	body []jNode
	els  []jNode
}
type jSet struct {
	name string
	e    jExpr
}
type jInclude struct{ e jExpr }

type jExpr interface{}
type jLit struct{ v any }
type jVar struct{ name string }
type jAttr struct {
	x    jExpr
	name string
}
type jIndex struct{ x, i jExpr }
type jCall struct {
	fn   string
	recv jExpr // for filters and methods: first argument
	args []jExpr
}
type jBin struct {
	op   string
	a, b jExpr
}
type jNot struct{ x jExpr }
type jNeg struct{ x jExpr }
type jList struct{ items []jExpr }
type jDict struct {
	keys []string
	vals []jExpr
}
type jCond struct{ cond, a, b jExpr } // a if cond else b

type Template struct {
	name  string
	nodes []jNode
}

// ---------------------------------------------------------------- lexing into raw pieces

type jPiece struct {
	kind byte // 't' text, 'e' {{ }}, 's' {% %}
	s    string
	line int
}

func jLex(src string) ([]jPiece, error) {
	var out []jPiece
	i, line := 0, 1
	trimNext := false
	lineStart := true
	for i < len(src) {
		j := strings.Index(src[i:], "{")
		for j >= 0 && i+j+1 < len(src) && !strings.ContainsRune("{%#", rune(src[i+j+1])) {
			k := strings.Index(src[i+j+1:], "{")
			if k < 0 {
				j = -1
				break
			}
			j = j + 1 + k
		}
		if j < 0 || i+j+1 >= len(src) {
			t := src[i:]
			if trimNext {
				t = strings.TrimLeft(t, " \t\r\n")
			}
			out = append(out, jPiece{'t', t, line})
			break
		}
		text := src[i : i+j]
		if trimNext {
			text = strings.TrimLeft(text, " \t\r\n")
			trimNext = false
		}
		open := src[i+j : i+j+2]
		closeTag := map[string]string{"{{": "}}", "{%": "%}", "{#": "#}"}[open]
		start := i + j + 2
		end := strings.Index(src[start:], closeTag)
		if end < 0 {
			return nil, fmt.Errorf("line %d: %s is never closed", line+strings.Count(src[i:i+j], "\n"), open)
		}
		inner := src[start : start+end]
		lstrip := strings.HasPrefix(inner, "-")
		rstrip := strings.HasSuffix(inner, "-")
		inner = strings.TrimSuffix(strings.TrimPrefix(inner, "-"), "-")
		ownLine := false
		if lstrip {
			text = strings.TrimRight(text, " \t\r\n")
		} else if open != "{{" {
			// lstrip_blocks: a block tag that starts its line takes the indentation with it.
			k := strings.LastIndex(text, "\n")
			if strings.Trim(text[k+1:], " \t") == "" && (k >= 0 || lineStart) {
				text = text[:k+1]
				ownLine = true
			}
		}
		out = append(out, jPiece{'t', text, line})
		line += strings.Count(src[i:start+end+2], "\n")
		switch open {
		case "{{":
			out = append(out, jPiece{'e', strings.TrimSpace(inner), line})
		case "{%":
			out = append(out, jPiece{'s', strings.TrimSpace(inner), line})
		}
		i = start + end + 2
		lineStart = false
		if rstrip {
			trimNext = true
		} else if open != "{{" && ownLine && i < len(src) && !strings.HasPrefix(strings.TrimSpace(inner), "include") {
			// trim_blocks: drop the newline after a block tag that sits on its own line.
			if src[i] == '\n' {
				i++
				line++
				lineStart = true
			} else if strings.HasPrefix(src[i:], "\r\n") {
				i += 2
				line++
				lineStart = true
			}
		}
	}
	return out, nil
}

// ---------------------------------------------------------------- statements

func parseTemplate(name, src string) (*Template, error) {
	pieces, err := jLex(src)
	if err != nil {
		return nil, err
	}
	p := &jStmtParser{pieces: pieces}
	nodes, stop, err := p.body()
	if err != nil {
		return nil, fmt.Errorf("%s: %v", name, err)
	}
	if stop != "" {
		return nil, fmt.Errorf("%s: unexpected {%% %s %%}", name, stop)
	}
	return &Template{name: name, nodes: nodes}, nil
}

type jStmtParser struct {
	pieces []jPiece
	i      int
}

func firstWord(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// body parses until a closing/branch tag (returned as stop).
func (p *jStmtParser) body() ([]jNode, string, error) {
	var nodes []jNode
	for p.i < len(p.pieces) {
		pc := p.pieces[p.i]
		p.i++
		switch pc.kind {
		case 't':
			if pc.s != "" {
				nodes = append(nodes, jText{pc.s})
			}
		case 'e':
			e, err := parseExpr(pc.s)
			if err != nil {
				return nil, "", fmt.Errorf("line %d: {{ %s }}: %v", pc.line, pc.s, err)
			}
			nodes = append(nodes, jOut{e})
		case 's':
			w := firstWord(pc.s)
			rest := strings.TrimSpace(strings.TrimPrefix(pc.s, w))
			switch w {
			case "if":
				n, err := p.ifStmt(rest, pc.line)
				if err != nil {
					return nil, "", err
				}
				nodes = append(nodes, n)
			case "for":
				n, err := p.forStmt(rest, pc.line)
				if err != nil {
					return nil, "", err
				}
				nodes = append(nodes, n)
			case "set":
				name, ex, ok := strings.Cut(rest, "=")
				if !ok {
					return nil, "", fmt.Errorf("line %d: set needs name = value", pc.line)
				}
				e, err := parseExpr(strings.TrimSpace(ex))
				if err != nil {
					return nil, "", fmt.Errorf("line %d: %v", pc.line, err)
				}
				nodes = append(nodes, jSet{strings.TrimSpace(name), e})
			case "include":
				e, err := parseExpr(rest)
				if err != nil {
					return nil, "", fmt.Errorf("line %d: %v", pc.line, err)
				}
				nodes = append(nodes, jInclude{e})
			case "elif", "else", "endif", "endfor":
				return nodes, pc.s, nil
			case "raw":
				for p.i < len(p.pieces) && !(p.pieces[p.i].kind == 's' && p.pieces[p.i].s == "endraw") {
					pp := p.pieces[p.i]
					switch pp.kind {
					case 'e':
						nodes = append(nodes, jText{"{{ " + pp.s + " }}"})
					case 's':
						nodes = append(nodes, jText{"{% " + pp.s + " %}"})
					default:
						nodes = append(nodes, jText{pp.s})
					}
					p.i++
				}
				p.i++
			default:
				return nil, "", fmt.Errorf("line %d: unknown tag {%% %s %%}", pc.line, w)
			}
		}
	}
	return nodes, "", nil
}

func (p *jStmtParser) ifStmt(cond string, line int) (jNode, error) {
	n := jIf{}
	for {
		e, err := parseExpr(cond)
		if err != nil {
			return nil, fmt.Errorf("line %d: if %s: %v", line, cond, err)
		}
		b, stop, err := p.body()
		if err != nil {
			return nil, err
		}
		n.conds = append(n.conds, e)
		n.bodies = append(n.bodies, b)
		switch firstWord(stop) {
		case "elif":
			cond = strings.TrimSpace(strings.TrimPrefix(stop, "elif"))
			continue
		case "else":
			b, stop, err = p.body()
			if err != nil {
				return nil, err
			}
			n.els = b
			if stop != "endif" {
				return nil, fmt.Errorf("line %d: if without endif", line)
			}
			return n, nil
		case "endif":
			return n, nil
		}
		return nil, fmt.Errorf("line %d: if without endif", line)
	}
}

func (p *jStmtParser) forStmt(spec string, line int) (jNode, error) {
	vars, iter, ok := strings.Cut(spec, " in ")
	if !ok {
		return nil, fmt.Errorf("line %d: for needs 'x in list'", line)
	}
	n := jFor{}
	if k, v, two := strings.Cut(vars, ","); two {
		n.k, n.v = strings.TrimSpace(k), strings.TrimSpace(v)
	} else {
		n.v = strings.TrimSpace(vars)
	}
	e, err := parseExpr(strings.TrimSpace(iter))
	if err != nil {
		return nil, fmt.Errorf("line %d: %v", line, err)
	}
	n.iter = e
	b, stop, err := p.body()
	if err != nil {
		return nil, err
	}
	n.body = b
	if stop == "else" {
		if n.els, stop, err = p.body(); err != nil {
			return nil, err
		}
	}
	if stop != "endfor" {
		return nil, fmt.Errorf("line %d: for without endfor", line)
	}
	return n, nil
}

// ---------------------------------------------------------------- expressions

type jTok struct {
	k string // num str id op
	s string
}

func jTokens(s string) ([]jTok, error) {
	var out []jTok
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c >= '0' && c <= '9':
			j := i
			for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == '.' && j+1 < len(s) && s[j+1] >= '0' && s[j+1] <= '9') {
				j++
			}
			out = append(out, jTok{"num", s[i:j]})
			i = j
		case c == '"' || c == '\'':
			j := i + 1
			var b strings.Builder
			for j < len(s) && s[j] != c {
				if s[j] == '\\' && j+1 < len(s) {
					j++
					switch s[j] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					default:
						b.WriteByte(s[j])
					}
				} else {
					b.WriteByte(s[j])
				}
				j++
			}
			if j >= len(s) {
				return nil, fmt.Errorf("unclosed string")
			}
			out = append(out, jTok{"str", b.String()})
			i = j + 1
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			j := i
			for j < len(s) && (s[j] == '_' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9') {
				j++
			}
			out = append(out, jTok{"id", s[i:j]})
			i = j
		default:
			two := ""
			if i+1 < len(s) {
				two = s[i : i+2]
			}
			switch two {
			case "==", "!=", "<=", ">=", "//", "&&", "||":
				out = append(out, jTok{"op", two})
				i += 2
				continue
			}
			if strings.ContainsRune("+-*/%<>()[]{}.,:|~!?=", rune(c)) {
				out = append(out, jTok{"op", string(c)})
				i++
				continue
			}
			return nil, fmt.Errorf("unexpected %q", string(c))
		}
	}
	return out, nil
}

type jExprParser struct {
	t []jTok
	i int
}

func parseExpr(s string) (jExpr, error) {
	toks, err := jTokens(s)
	if err != nil {
		return nil, err
	}
	p := &jExprParser{t: toks}
	e, err := p.ternary()
	if err != nil {
		return nil, err
	}
	if p.i < len(p.t) {
		return nil, fmt.Errorf("unexpected %q", p.t[p.i].s)
	}
	return e, nil
}

func (p *jExprParser) peek(s string) bool {
	return p.i < len(p.t) && (p.t[p.i].k == "op" || p.t[p.i].k == "id") && p.t[p.i].s == s
}

func (p *jExprParser) eat(s string) bool {
	if p.peek(s) {
		p.i++
		return true
	}
	return false
}

func (p *jExprParser) ternary() (jExpr, error) {
	a, err := p.or()
	if err != nil {
		return nil, err
	}
	if p.eat("if") {
		c, err := p.or()
		if err != nil {
			return nil, err
		}
		var b jExpr = jLit{nil}
		if p.eat("else") {
			if b, err = p.ternary(); err != nil {
				return nil, err
			}
		}
		return jCond{c, a, b}, nil
	}
	return a, nil
}

func (p *jExprParser) or() (jExpr, error) {
	a, err := p.and()
	if err != nil {
		return nil, err
	}
	for p.eat("or") || p.eat("||") {
		b, err := p.and()
		if err != nil {
			return nil, err
		}
		a = jBin{"or", a, b}
	}
	return a, nil
}

func (p *jExprParser) and() (jExpr, error) {
	a, err := p.not()
	if err != nil {
		return nil, err
	}
	for p.eat("and") || p.eat("&&") {
		b, err := p.not()
		if err != nil {
			return nil, err
		}
		a = jBin{"and", a, b}
	}
	return a, nil
}

func (p *jExprParser) not() (jExpr, error) {
	if p.eat("not") || p.eat("!") {
		x, err := p.not()
		return jNot{x}, err
	}
	return p.cmp()
}

func (p *jExprParser) cmp() (jExpr, error) {
	a, err := p.add()
	if err != nil {
		return nil, err
	}
	for {
		var op string
		switch {
		case p.eat("=="):
			op = "=="
		case p.eat("!="):
			op = "!="
		case p.eat("<="):
			op = "<="
		case p.eat(">="):
			op = ">="
		case p.eat("<"):
			op = "<"
		case p.eat(">"):
			op = ">"
		case p.eat("in"):
			op = "in"
		case p.peek("not") && p.i+1 < len(p.t) && p.t[p.i+1].s == "in":
			p.i += 2
			op = "not in"
		case p.eat("is"):
			neg := p.eat("not")
			if p.i >= len(p.t) {
				return nil, fmt.Errorf("is what?")
			}
			test := p.t[p.i].s
			p.i++
			var e jExpr = jCall{fn: "is_" + test, args: []jExpr{a}}
			if neg {
				e = jNot{e}
			}
			a = e
			continue
		default:
			return a, nil
		}
		b, err := p.add()
		if err != nil {
			return nil, err
		}
		a = jBin{op, a, b}
	}
}

func (p *jExprParser) add() (jExpr, error) {
	a, err := p.mul()
	if err != nil {
		return nil, err
	}
	for {
		var op string
		switch {
		case p.eat("+"):
			op = "+"
		case p.eat("-"):
			op = "-"
		case p.eat("~"):
			op = "~"
		default:
			return a, nil
		}
		b, err := p.mul()
		if err != nil {
			return nil, err
		}
		a = jBin{op, a, b}
	}
}

func (p *jExprParser) mul() (jExpr, error) {
	a, err := p.unary()
	if err != nil {
		return nil, err
	}
	for {
		var op string
		switch {
		case p.eat("*"):
			op = "*"
		case p.eat("//"):
			op = "//"
		case p.eat("/"):
			op = "/"
		case p.eat("%"):
			op = "%"
		default:
			return a, nil
		}
		b, err := p.unary()
		if err != nil {
			return nil, err
		}
		a = jBin{op, a, b}
	}
}

func (p *jExprParser) unary() (jExpr, error) {
	if p.eat("-") {
		x, err := p.unary()
		return jNeg{x}, err
	}
	return p.postfix()
}

func (p *jExprParser) args(close string) ([]jExpr, error) {
	var out []jExpr
	for !p.eat(close) {
		if p.i >= len(p.t) {
			return nil, fmt.Errorf("missing %s", close)
		}
		// keyword arguments are accepted and passed positionally
		if p.i+1 < len(p.t) && p.t[p.i].k == "id" && p.t[p.i+1].s == "=" {
			p.i += 2
		}
		e, err := p.ternary()
		if err != nil {
			return nil, err
		}
		out = append(out, e)
		if !p.eat(",") && !p.peek(close) {
			return nil, fmt.Errorf("expected , or %s", close)
		}
	}
	return out, nil
}

func (p *jExprParser) postfix() (jExpr, error) {
	x, err := p.primary()
	if err != nil {
		return nil, err
	}
	for {
		switch {
		case p.eat("."):
			if p.i >= len(p.t) {
				return nil, fmt.Errorf("missing name after .")
			}
			name := p.t[p.i].s
			p.i++
			if p.eat("(") {
				a, err := p.args(")")
				if err != nil {
					return nil, err
				}
				x = jCall{fn: name, recv: x, args: a}
			} else {
				x = jAttr{x, name}
			}
		case p.eat("["):
			i, err := p.ternary()
			if err != nil {
				return nil, err
			}
			if !p.eat("]") {
				return nil, fmt.Errorf("missing ]")
			}
			x = jIndex{x, i}
		case p.eat("|"):
			if p.i >= len(p.t) {
				return nil, fmt.Errorf("missing filter name")
			}
			name := p.t[p.i].s
			p.i++
			var a []jExpr
			if p.eat("(") {
				if a, err = p.args(")"); err != nil {
					return nil, err
				}
			}
			x = jCall{fn: name, recv: x, args: a}
		default:
			return x, nil
		}
	}
}

func (p *jExprParser) primary() (jExpr, error) {
	if p.i >= len(p.t) {
		return nil, fmt.Errorf("unexpected end")
	}
	t := p.t[p.i]
	p.i++
	switch t.k {
	case "num":
		if strings.Contains(t.s, ".") {
			f, _ := strconv.ParseFloat(t.s, 64)
			return jLit{f}, nil
		}
		n, _ := strconv.ParseInt(t.s, 10, 64)
		return jLit{n}, nil
	case "str":
		return jLit{t.s}, nil
	case "id":
		switch t.s {
		case "true", "True":
			return jLit{true}, nil
		case "false", "False":
			return jLit{false}, nil
		case "none", "None", "null":
			return jLit{nil}, nil
		}
		if p.eat("(") {
			a, err := p.args(")")
			if err != nil {
				return nil, err
			}
			return jCall{fn: t.s, args: a}, nil
		}
		return jVar{t.s}, nil
	case "op":
		switch t.s {
		case "(":
			e, err := p.ternary()
			if err != nil {
				return nil, err
			}
			if !p.eat(")") {
				return nil, fmt.Errorf("missing )")
			}
			return e, nil
		case "[":
			a, err := p.args("]")
			return jList{a}, err
		case "{":
			d := jDict{}
			for !p.eat("}") {
				k, err := p.primary()
				if err != nil {
					return nil, err
				}
				if !p.eat(":") {
					return nil, fmt.Errorf("missing : in dict")
				}
				v, err := p.ternary()
				if err != nil {
					return nil, err
				}
				var ks string
				switch kk := k.(type) {
				case jLit:
					ks = fmt.Sprint(kk.v)
				case jVar:
					ks = kk.name
				}
				d.keys = append(d.keys, ks)
				d.vals = append(d.vals, v)
				p.eat(",")
			}
			return d, nil
		}
	}
	return nil, fmt.Errorf("unexpected %q", t.s)
}

// ---------------------------------------------------------------- evaluation

type jFunc func(args []any) (any, error)

type jCtx struct {
	vars    map[string]any
	funcs   map[string]jFunc
	out     strings.Builder
	include func(name string) (*Template, error)
	depth   int
}

// Render runs a template with variables; funcs are the global helpers + decorators.
func (t *Template) Render(vars map[string]any) (string, error) {
	c := &jCtx{vars: map[string]any{}, funcs: templateFuncs(), include: loadSubTemplate}
	for k, v := range vars {
		c.vars[k] = jValue(v)
	}
	if err := c.run(t.nodes); err != nil {
		return c.out.String(), fmt.Errorf("%s: %v", t.name, err)
	}
	return c.out.String(), nil
}

// renderString parses and renders template text in one go.
func renderString(name, src string, vars map[string]any) (string, error) {
	t, err := parseTemplate(name, src)
	if err != nil {
		return "", err
	}
	return t.Render(vars)
}

func (c *jCtx) run(nodes []jNode) error {
	for _, n := range nodes {
		switch n := n.(type) {
		case jText:
			c.out.WriteString(n.s)
		case jOut:
			v, err := c.eval(n.e)
			if err != nil {
				return err
			}
			c.out.WriteString(jString(v))
		case jSet:
			v, err := c.eval(n.e)
			if err != nil {
				return err
			}
			c.vars[n.name] = v
		case jIf:
			done := false
			for i, cond := range n.conds {
				v, err := c.eval(cond)
				if err != nil {
					return err
				}
				if jTruthy(v) {
					if err := c.run(n.bodies[i]); err != nil {
						return err
					}
					done = true
					break
				}
			}
			if !done && n.els != nil {
				if err := c.run(n.els); err != nil {
					return err
				}
			}
		case jFor:
			v, err := c.eval(n.iter)
			if err != nil {
				return err
			}
			type kv struct{ k, v any }
			var items []kv
			switch x := v.(type) {
			case []any:
				for i, e := range x {
					items = append(items, kv{int64(i), e})
				}
			case map[string]any:
				keys := make([]string, 0, len(x))
				for k := range x {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					if n.k == "" {
						items = append(items, kv{k, k})
					} else {
						items = append(items, kv{k, x[k]})
					}
				}
			case string:
				for i, r := range x {
					items = append(items, kv{int64(i), string(r)})
				}
			}
			if len(items) == 0 {
				if err := c.run(n.els); err != nil {
					return err
				}
				continue
			}
			saveV, hadV := c.vars[n.v]
			saveK, hadK := c.vars[n.k]
			saveLoop, hadLoop := c.vars["loop"]
			for i, it := range items {
				c.vars[n.v] = it.v
				if n.k != "" {
					c.vars[n.k] = it.k
				}
				c.vars["loop"] = map[string]any{"index": int64(i + 1), "index0": int64(i), "first": i == 0, "last": i == len(items)-1,
					"is_first": i == 0, "is_last": i == len(items)-1, "length": int64(len(items)), "parent": saveLoop}
				if err := c.run(n.body); err != nil {
					return err
				}
			}
			restore := func(k string, v any, had bool) {
				if k == "" {
					return
				}
				if had {
					c.vars[k] = v
				} else {
					delete(c.vars, k)
				}
			}
			restore(n.v, saveV, hadV)
			restore(n.k, saveK, hadK)
			restore("loop", saveLoop, hadLoop)
		case jInclude:
			v, err := c.eval(n.e)
			if err != nil {
				return err
			}
			s, err := c.renderSub(jString(v))
			if err != nil {
				return err
			}
			c.out.WriteString(s)
		}
	}
	return nil
}

func (c *jCtx) renderSub(name string) (string, error) {
	if c.depth > 8 {
		return "", fmt.Errorf("templates include each other too deeply (%s)", name)
	}
	t, err := c.include(name)
	if err != nil {
		return "", err
	}
	sub := &jCtx{vars: c.vars, funcs: c.funcs, include: c.include, depth: c.depth + 1}
	if err := sub.run(t.nodes); err != nil {
		return "", fmt.Errorf("%s: %v", name, err)
	}
	return sub.out.String(), nil
}

func (c *jCtx) eval(e jExpr) (any, error) {
	switch e := e.(type) {
	case jLit:
		return e.v, nil
	case jVar:
		if v, ok := c.vars[e.name]; ok {
			return v, nil
		}
		if f, ok := c.funcs[e.name]; ok { // a zero-argument decorator used like a variable: {{ random }}
			if v, err := f(nil); err == nil {
				return jValue(v), nil
			}
		}
		return nil, nil
	case jAttr:
		x, err := c.eval(e.x)
		if err != nil {
			return nil, err
		}
		return jGet(x, e.name), nil
	case jIndex:
		x, err := c.eval(e.x)
		if err != nil {
			return nil, err
		}
		i, err := c.eval(e.i)
		if err != nil {
			return nil, err
		}
		if s, ok := i.(string); ok {
			return jGet(x, s), nil
		}
		return jAt(x, jInt(i)), nil
	case jCall:
		var args []any
		if e.recv != nil {
			r, err := c.eval(e.recv)
			if err != nil {
				return nil, err
			}
			args = append(args, r)
		}
		for _, a := range e.args {
			v, err := c.eval(a)
			if err != nil {
				return nil, err
			}
			args = append(args, v)
		}
		if e.fn == "render_template" || e.fn == "render_subcomponent" {
			if len(args) == 0 {
				return "", nil
			}
			return c.renderSub(jString(args[0]))
		}
		f, ok := c.funcs[e.fn]
		if !ok {
			return nil, fmt.Errorf("unknown function or decorator %q", e.fn)
		}
		v, err := f(args)
		if err != nil {
			return nil, fmt.Errorf("%s(): %v", e.fn, err)
		}
		return jValue(v), nil
	case jNot:
		v, err := c.eval(e.x)
		return !jTruthy(v), err
	case jNeg:
		v, err := c.eval(e.x)
		if i, ok := v.(int64); ok {
			return -i, err
		}
		return -jFloat(v), err
	case jCond:
		v, err := c.eval(e.cond)
		if err != nil {
			return nil, err
		}
		if jTruthy(v) {
			return c.eval(e.a)
		}
		return c.eval(e.b)
	case jList:
		out := make([]any, 0, len(e.items))
		for _, it := range e.items {
			v, err := c.eval(it)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case jDict:
		out := map[string]any{}
		for i, k := range e.keys {
			v, err := c.eval(e.vals[i])
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	case jBin:
		a, err := c.eval(e.a)
		if err != nil {
			return nil, err
		}
		if e.op == "and" {
			if !jTruthy(a) {
				return false, nil
			}
			b, err := c.eval(e.b)
			return jTruthy(b), err
		}
		if e.op == "or" {
			if jTruthy(a) {
				return a, nil
			}
			return c.eval(e.b)
		}
		b, err := c.eval(e.b)
		if err != nil {
			return nil, err
		}
		return jBinary(e.op, a, b)
	}
	return nil, fmt.Errorf("bad expression")
}

func jBinary(op string, a, b any) (any, error) {
	switch op {
	case "==":
		return jEqual(a, b), nil
	case "!=":
		return !jEqual(a, b), nil
	case "<", ">", "<=", ">=":
		var r int
		as, aok := a.(string)
		bs, bok := b.(string)
		if aok && bok {
			r = strings.Compare(as, bs)
		} else {
			x, y := jFloat(a), jFloat(b)
			switch {
			case x < y:
				r = -1
			case x > y:
				r = 1
			}
		}
		switch op {
		case "<":
			return r < 0, nil
		case ">":
			return r > 0, nil
		case "<=":
			return r <= 0, nil
		}
		return r >= 0, nil
	case "in", "not in":
		in := jContains(b, a)
		if op == "in" {
			return in, nil
		}
		return !in, nil
	case "~":
		return jString(a) + jString(b), nil
	case "+":
		if as, ok := a.(string); ok {
			return as + jString(b), nil
		}
		if al, ok := a.([]any); ok {
			if bl, ok := b.([]any); ok {
				return append(append([]any{}, al...), bl...), nil
			}
		}
		fallthrough
	case "-", "*":
		ai, aInt := a.(int64)
		bi, bInt := b.(int64)
		if aInt && bInt {
			switch op {
			case "+":
				return ai + bi, nil
			case "-":
				return ai - bi, nil
			}
			return ai * bi, nil
		}
		x, y := jFloat(a), jFloat(b)
		switch op {
		case "+":
			return x + y, nil
		case "-":
			return x - y, nil
		}
		return x * y, nil
	case "/":
		y := jFloat(b)
		if y == 0 {
			return int64(0), nil
		}
		return jFloat(a) / y, nil
	case "//":
		y := jFloat(b)
		if y == 0 {
			return int64(0), nil
		}
		return int64(math.Floor(jFloat(a) / y)), nil
	case "%":
		y := jInt(b)
		if y == 0 {
			return int64(0), nil
		}
		x := jInt(a) % y
		if x < 0 {
			x += y
		}
		return x, nil
	}
	return nil, fmt.Errorf("unknown operator %s", op)
}

// ---------------------------------------------------------------- values

// jValue turns Go values (structs, typed slices/maps, ints) into the template's types.
func jValue(v any) any {
	switch x := v.(type) {
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return int64(x) // JSON numbers: 42, not 42.0
		}
		return x
	case []any:
		for i := range x {
			x[i] = jValue(x[i])
		}
		return x
	case map[string]any:
		for k := range x {
			x[k] = jValue(x[k])
		}
		return x
	case nil, bool, string, int64:
		return x
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case uint32:
		return int64(x)
	case uint64:
		return int64(x)
	case float32:
		return float64(x)
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case map[string]string:
		out := map[string]any{}
		for k, s := range x {
			out[k] = s
		}
		return out
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	case reflect.String:
		return rv.String()
	case reflect.Bool:
		return rv.Bool()
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	var out any
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	_ = d.Decode(&out)
	return fixNumbers(out)
}

func fixNumbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		f, _ := x.Float64()
		return f
	case []any:
		for i := range x {
			x[i] = fixNumbers(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = fixNumbers(x[k])
		}
	}
	return v
}

func jTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != "" && x != "false"
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

func jString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatFloat(x, 'f', 1, 64)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case map[string]any:
		if n, ok := x["__str__"].(string); ok { // actors print as their name: {{ player }} == {{ player.name }}
			return n
		}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func jFloat(v any) float64 {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case float64:
		return x
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	}
	return 0
}

func jInt(v any) int64 {
	if i, ok := v.(int64); ok {
		return i
	}
	return int64(jFloat(v))
}

func jEqual(a, b any) bool {
	switch x := a.(type) {
	case int64, float64:
		switch b.(type) {
		case int64, float64:
			return jFloat(a) == jFloat(b)
		case string:
			return jString(a) == b
		}
	case string:
		switch b.(type) {
		case int64, float64:
			return x == jString(b)
		}
	case nil:
		return b == nil || b == ""
	}
	if b == nil {
		return a == nil || a == ""
	}
	return jString(a) == jString(b)
}

func jContains(hay, needle any) bool {
	switch h := hay.(type) {
	case string:
		return strings.Contains(h, jString(needle))
	case []any:
		for _, e := range h {
			if jEqual(e, needle) {
				return true
			}
		}
	case map[string]any:
		_, ok := h[jString(needle)]
		return ok
	}
	return false
}

func jGet(x any, name string) any {
	switch m := x.(type) {
	case map[string]any:
		if v, ok := m[name]; ok {
			return v
		}
		// SkyrimNet uses both "UUID" and "uuid", "isFemale" and "is_female"
		for k, v := range m {
			if strings.EqualFold(strings.ReplaceAll(k, "_", ""), strings.ReplaceAll(name, "_", "")) {
				return v
			}
		}
	case []any:
		switch name {
		case "length", "size":
			return int64(len(m))
		}
	case string:
		if name == "length" {
			return int64(len(m))
		}
	}
	return nil
}

func jAt(x any, i int64) any {
	switch l := x.(type) {
	case []any:
		if i < 0 {
			i += int64(len(l))
		}
		if i >= 0 && i < int64(len(l)) {
			return l[i]
		}
	case string:
		r := []rune(l)
		if i < 0 {
			i += int64(len(r))
		}
		if i >= 0 && i < int64(len(r)) {
			return string(r[i])
		}
	}
	return nil
}
