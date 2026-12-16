package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A small YAML reader/writer for SkyrimNet-format action and trigger files (block maps and lists,
// "- key: value" list items, quoted and plain scalars, | and > block text, [a, b] and {k: v} flow
// collections, # comments). ViceNet has no third-party dependencies, so it carries its own.

type yamlParser struct {
	lines []string
	i     int
}

func yamlParse(src string) (any, error) {
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\t", "  ")
	p := &yamlParser{lines: strings.Split(src, "\n")}
	var docs []any
	for {
		p.skipBlank()
		if p.i >= len(p.lines) {
			break
		}
		if strings.TrimSpace(p.lines[p.i]) == "---" {
			p.i++
			continue
		}
		v, err := p.node(0)
		if err != nil {
			return nil, err
		}
		docs = append(docs, v)
		p.skipBlank()
		if p.i < len(p.lines) && strings.TrimSpace(p.lines[p.i]) != "---" {
			return nil, fmt.Errorf("line %d: unexpected indentation", p.i+1)
		}
	}
	if len(docs) == 0 {
		return nil, nil
	}
	if len(docs) == 1 {
		return docs[0], nil
	}
	return docs, nil
}

func indentOf(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }

func (p *yamlParser) skipBlank() {
	for p.i < len(p.lines) {
		t := strings.TrimSpace(p.lines[p.i])
		if t == "" || strings.HasPrefix(t, "#") {
			p.i++
			continue
		}
		return
	}
}

func isSeqItem(t string) bool { return t == "-" || strings.HasPrefix(t, "- ") }

func (p *yamlParser) node(min int) (any, error) {
	p.skipBlank()
	if p.i >= len(p.lines) {
		return nil, nil
	}
	line := p.lines[p.i]
	ind := indentOf(line)
	if ind < min {
		return nil, nil
	}
	t := strings.TrimSpace(line)
	if isSeqItem(t) {
		return p.seq(ind)
	}
	if _, _, ok := splitKey(t); ok {
		return p.mapping(ind)
	}
	p.i++
	return yamlScalar(t)
}

func (p *yamlParser) seq(ind int) (any, error) {
	out := []any{}
	for {
		p.skipBlank()
		if p.i >= len(p.lines) {
			return out, nil
		}
		line := p.lines[p.i]
		t := strings.TrimSpace(line)
		if indentOf(line) != ind || !isSeqItem(t) {
			return out, nil
		}
		rest := strings.TrimSpace(strings.TrimPrefix(t, "-"))
		if rest == "" {
			p.i++
			v, err := p.node(ind + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			continue
		}
		if _, _, ok := splitKey(rest); ok && !strings.HasPrefix(rest, "{") && !strings.HasPrefix(rest, "[") {
			// "- key: value": a map whose keys line up with "key".
			col := ind + 1 + (len(strings.TrimPrefix(t, "-")) - len(strings.TrimLeft(strings.TrimPrefix(t, "-"), " ")))
			p.lines[p.i] = strings.Repeat(" ", col) + rest
			v, err := p.mapping(col)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			continue
		}
		p.i++
		if rest == "|" || rest == ">" || rest == "|-" || rest == ">-" {
			out = append(out, p.block(ind, rest))
			continue
		}
		v, err := yamlScalar(rest)
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", p.i, err)
		}
		out = append(out, v)
	}
}

// splitKey finds "key: value" (or "key:") outside quotes.
func splitKey(t string) (string, string, bool) {
	if t == "" || t[0] == '#' || isSeqItem(t) {
		return "", "", false
	}
	if t[0] == '"' || t[0] == '\'' {
		q := t[0]
		for j := 1; j < len(t); j++ {
			if t[j] == '\\' && q == '"' {
				j++
				continue
			}
			if t[j] == q {
				if q == '\'' && j+1 < len(t) && t[j+1] == '\'' {
					j++
					continue
				}
				rest := t[j+1:]
				if strings.HasPrefix(rest, ":") && (len(rest) == 1 || rest[1] == ' ') {
					k, err := yamlScalar(t[:j+1])
					if err != nil {
						return "", "", false
					}
					return fmt.Sprint(k), strings.TrimSpace(rest[1:]), true
				}
				return "", "", false
			}
		}
		return "", "", false
	}
	if t[0] == '{' || t[0] == '[' {
		return "", "", false
	}
	for j := 0; j < len(t); j++ {
		if t[j] == ':' && (j+1 == len(t) || t[j+1] == ' ') {
			return strings.TrimSpace(t[:j]), strings.TrimSpace(t[j+1:]), true
		}
		if t[j] == ' ' && j+1 < len(t) && t[j+1] == '#' {
			return "", "", false
		}
	}
	return "", "", false
}

func (p *yamlParser) mapping(ind int) (any, error) {
	out := map[string]any{}
	for {
		p.skipBlank()
		if p.i >= len(p.lines) {
			return out, nil
		}
		line := p.lines[p.i]
		t := strings.TrimSpace(line)
		if indentOf(line) != ind || isSeqItem(t) {
			return out, nil
		}
		k, v, ok := splitKey(t)
		if !ok {
			return nil, fmt.Errorf("line %d: expected \"key: value\", got %q", p.i+1, t)
		}
		p.i++
		v = stripComment(v)
		switch {
		case v == "":
			p.skipBlank()
			if p.i < len(p.lines) && indentOf(p.lines[p.i]) == ind && isSeqItem(strings.TrimSpace(p.lines[p.i])) {
				child, err := p.seq(ind)
				if err != nil {
					return nil, err
				}
				out[k] = child
			} else {
				child, err := p.node(ind + 1)
				if err != nil {
					return nil, err
				}
				out[k] = child
			}
		case strings.HasPrefix(v, "|") || strings.HasPrefix(v, ">"):
			out[k] = p.block(ind, v)
		default:
			sv, err := yamlScalar(v)
			if err != nil {
				return nil, fmt.Errorf("line %d: %v", p.i, err)
			}
			out[k] = sv
		}
	}
}

// block reads | (literal) or > (folded) text indented under the key.
func (p *yamlParser) block(ind int, style string) string {
	var raw []string
	bi := -1
	for p.i < len(p.lines) {
		l := p.lines[p.i]
		if strings.TrimSpace(l) == "" {
			raw = append(raw, "")
			p.i++
			continue
		}
		li := indentOf(l)
		if li <= ind {
			break
		}
		if bi < 0 {
			bi = li
		}
		if li < bi {
			break
		}
		raw = append(raw, l[bi:])
		p.i++
	}
	for len(raw) > 0 && raw[len(raw)-1] == "" {
		raw = raw[:len(raw)-1]
	}
	var s string
	if strings.HasPrefix(style, ">") {
		var b strings.Builder
		for i, l := range raw {
			if l == "" {
				b.WriteString("\n")
				continue
			}
			if i > 0 && raw[i-1] != "" {
				b.WriteString(" ")
			}
			b.WriteString(l)
		}
		s = b.String()
	} else {
		s = strings.Join(raw, "\n")
	}
	if !strings.HasSuffix(style, "-") && s != "" {
		s += "\n"
	}
	return s
}

func stripComment(v string) string {
	inQ := byte(0)
	for j := 0; j < len(v); j++ {
		c := v[j]
		switch {
		case inQ != 0:
			if c == '\\' && inQ == '"' {
				j++
			} else if c == inQ {
				inQ = 0
			}
		case c == '"' || c == '\'':
			if j == 0 || v[j-1] == ' ' || v[j-1] == '[' || v[j-1] == '{' || v[j-1] == ',' || v[j-1] == ':' {
				inQ = c
			}
		case c == '#' && (j == 0 || v[j-1] == ' '):
			return strings.TrimSpace(v[:j])
		}
	}
	return strings.TrimSpace(v)
}

func yamlScalar(v string) (any, error) {
	v = stripComment(v)
	if v == "" {
		return nil, nil
	}
	switch v[0] {
	case '"':
		s, err := strconv.Unquote(v)
		if err != nil {
			// YAML allows some escapes Go doesn't; fall back to the raw text.
			if len(v) >= 2 && v[len(v)-1] == '"' {
				return strings.ReplaceAll(v[1:len(v)-1], `\"`, `"`), nil
			}
			return nil, fmt.Errorf("bad quoted string %s", v)
		}
		return s, nil
	case '\'':
		if len(v) < 2 || v[len(v)-1] != '\'' {
			return nil, fmt.Errorf("bad quoted string %s", v)
		}
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'"), nil
	case '[', '{':
		f := &flowParser{s: v}
		x, err := f.value()
		if err != nil {
			return nil, err
		}
		return x, nil
	}
	return plainScalar(v), nil
}

func plainScalar(v string) any {
	switch strings.ToLower(v) {
	case "true", "yes", "on":
		return true
	case "false", "no", "off":
		return false
	case "null", "~":
		return nil
	}
	if i, err := strconv.ParseInt(v, 10, 64); err == nil {
		return i
	}
	if strings.HasPrefix(v, "0x") {
		if i, err := strconv.ParseInt(v[2:], 16, 64); err == nil {
			return i
		}
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil && strings.ContainsAny(v, "0123456789") {
		return f
	}
	return v
}

type flowParser struct {
	s string
	i int
}

func (f *flowParser) ws() {
	for f.i < len(f.s) && (f.s[f.i] == ' ' || f.s[f.i] == '\n') {
		f.i++
	}
}

func (f *flowParser) value() (any, error) {
	f.ws()
	if f.i >= len(f.s) {
		return nil, fmt.Errorf("unexpected end of %q", f.s)
	}
	switch f.s[f.i] {
	case '[':
		f.i++
		out := []any{}
		for {
			f.ws()
			if f.i < len(f.s) && f.s[f.i] == ']' {
				f.i++
				return out, nil
			}
			v, err := f.value()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			f.ws()
			if f.i < len(f.s) && f.s[f.i] == ',' {
				f.i++
			}
			if f.i >= len(f.s) {
				return nil, fmt.Errorf("unclosed [ in %q", f.s)
			}
		}
	case '{':
		f.i++
		out := map[string]any{}
		for {
			f.ws()
			if f.i < len(f.s) && f.s[f.i] == '}' {
				f.i++
				return out, nil
			}
			k, err := f.value()
			if err != nil {
				return nil, err
			}
			f.ws()
			var v any
			if f.i < len(f.s) && f.s[f.i] == ':' {
				f.i++
				if v, err = f.value(); err != nil {
					return nil, err
				}
			}
			out[fmt.Sprint(k)] = v
			f.ws()
			if f.i < len(f.s) && f.s[f.i] == ',' {
				f.i++
			}
			if f.i >= len(f.s) {
				return nil, fmt.Errorf("unclosed { in %q", f.s)
			}
		}
	case '"', '\'':
		q := f.s[f.i]
		j := f.i + 1
		for j < len(f.s) {
			if f.s[j] == '\\' && q == '"' {
				j += 2
				continue
			}
			if f.s[j] == q {
				if q == '\'' && j+1 < len(f.s) && f.s[j+1] == '\'' {
					j += 2
					continue
				}
				break
			}
			j++
		}
		if j >= len(f.s) {
			return nil, fmt.Errorf("unclosed quote in %q", f.s)
		}
		tok := f.s[f.i : j+1]
		f.i = j + 1
		return yamlScalar(tok)
	}
	j := f.i
	for j < len(f.s) && !strings.ContainsRune(",]}", rune(f.s[j])) && !(f.s[j] == ':' && (j+1 == len(f.s) || f.s[j+1] == ' ')) {
		j++
	}
	tok := strings.TrimSpace(f.s[f.i:j])
	f.i = j
	return plainScalar(tok), nil
}

// yamlDecode parses YAML into a JSON-tagged struct (via JSON).
func yamlDecode(src string, out any) error {
	v, err := yamlParse(src)
	if err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// ---------------------------------------------------------------- writer

// yamlEncode writes a struct (JSON tags, field order kept), map, slice or scalar as YAML.
func yamlEncode(v any) string {
	var b strings.Builder
	yamlWrite(&b, reflect.ValueOf(v), 0, false)
	return b.String()
}

func yamlQuote(s string) string {
	if s == "" {
		return `""`
	}
	needs := strings.ContainsAny(s, ":#{}[],&*!|>'\"%@`\n") || strings.TrimSpace(s) != s ||
		strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "?")
	if _, ok := plainScalar(s).(string); !ok {
		needs = true
	}
	if !needs {
		return s
	}
	return strconv.Quote(s)
}

func isEmptyValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String, reflect.Slice, reflect.Map, reflect.Array:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int64, reflect.Int32:
		return v.Int() == 0
	case reflect.Float64, reflect.Float32:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	}
	return false
}

func isScalarKind(v reflect.Value) bool {
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return true
		}
		v = v.Elem()
	}
	if _, ok := v.Interface().(time.Time); ok {
		return true
	}
	switch v.Kind() {
	case reflect.Map, reflect.Struct:
		return len(yamlFields(v)) == 0
	case reflect.Slice, reflect.Array:
		return v.Len() == 0
	}
	return true
}

func scalarText(v reflect.Value, ind int) string {
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return "null"
		}
		v = v.Elem()
	}
	if t, ok := v.Interface().(time.Time); ok {
		return yamlQuote(t.Format(time.RFC3339))
	}
	switch v.Kind() {
	case reflect.Map, reflect.Struct:
		return "{}"
	case reflect.String:
		s := v.String()
		if strings.Contains(s, "\n") {
			pad := strings.Repeat(" ", ind+2)
			lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
			style := "|"
			if !strings.HasSuffix(s, "\n") {
				style = "|-"
			}
			for i := range lines {
				if lines[i] != "" {
					lines[i] = pad + lines[i]
				}
			}
			return style + "\n" + strings.Join(lines, "\n")
		}
		return yamlQuote(s)
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Int, reflect.Int64, reflect.Int32:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Float64, reflect.Float32:
		return strconv.FormatFloat(v.Float(), 'f', -1, 64)
	case reflect.Slice, reflect.Array:
		return "[]"
	}
	return yamlQuote(fmt.Sprint(v.Interface()))
}

type yfield struct {
	key string
	val reflect.Value
}

func yamlFields(v reflect.Value) []yfield {
	var out []yfield
	switch v.Kind() {
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			if name == "" {
				name = f.Name
			}
			fv := v.Field(i)
			if strings.Contains(opts, "omitempty") && isEmptyValue(fv) {
				continue
			}
			out = append(out, yfield{name, fv})
		}
	case reflect.Map:
		keys := v.MapKeys()
		sort.Slice(keys, func(a, b int) bool { return fmt.Sprint(keys[a]) < fmt.Sprint(keys[b]) })
		for _, k := range keys {
			out = append(out, yfield{fmt.Sprint(k.Interface()), v.MapIndex(k)})
		}
	}
	return out
}

func yamlWrite(b *strings.Builder, v reflect.Value, ind int, inSeq bool) {
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer {
		if v.IsNil() {
			b.WriteString("null\n")
			return
		}
		v = v.Elem()
	}
	pad := strings.Repeat(" ", ind)
	switch v.Kind() {
	case reflect.Struct, reflect.Map:
		fs := yamlFields(v)
		if len(fs) == 0 {
			b.WriteString("{}\n")
			return
		}
		for i, f := range fs {
			if !(inSeq && i == 0) {
				b.WriteString(pad)
			}
			b.WriteString(yamlQuote(f.key) + ":")
			if isScalarKind(f.val) {
				b.WriteString(" " + scalarText(f.val, ind) + "\n")
				continue
			}
			b.WriteString("\n")
			inner := f.val
			for inner.Kind() == reflect.Interface || inner.Kind() == reflect.Pointer {
				inner = inner.Elem()
			}
			if inner.Kind() == reflect.Slice || inner.Kind() == reflect.Array {
				yamlWrite(b, inner, ind, false)
			} else {
				yamlWrite(b, inner, ind+2, false)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			e := v.Index(i)
			b.WriteString(pad + "- ")
			if isScalarKind(e) {
				b.WriteString(scalarText(e, ind) + "\n")
				continue
			}
			yamlWrite(b, e, ind+2, true)
		}
	default:
		b.WriteString(scalarText(v, ind) + "\n")
	}
}
