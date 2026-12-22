package server

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Reading an app's menu from its source: a TypeScript/JavaScript file whose
// menu rows are object literals ({ id: 'roi', label: 'ROI', path: '/roi' }),
// grouped in sections ({ header: 'Insights', items: [...] }) and shown under
// conditions (isAdmin ? [...] : [], if (isAdmin) { ... }). Nothing is run: the
// file is cut into tokens, the rows are picked out with the conditions around
// them, and those are worked out as boolean logic to say who sees the page.

// menuPage is one page of the menu.
type menuPage struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Path     string   `json:"path"`
	Section  string   `json:"section"`
	Internal bool     `json:"internal"` // drawn as Internal
	Soon     bool     `json:"soon"`     // in the menu, but its screen doesn't exist yet
	Who      string   `json:"who"`      // everyone | some | admins
	Why      []string `json:"why"`      // what it depends on besides being an admin

	strs []string // every text in the row (a page it replaced is often named by its old address)
}

type jsKind byte

const (
	jsIdent jsKind = iota
	jsStr
	jsPunct
	jsOther
)

type jsTok struct {
	kind jsKind
	s    string
}

func jsTokens(src string) []jsTok {
	var out []jsTok
	r := []rune(src)
	n := len(r)
	word := func(c rune) bool { return c == '_' || c == '$' || unicode.IsLetter(c) || unicode.IsDigit(c) }
	for i := 0; i < n; {
		c := r[i]
		switch {
		case unicode.IsSpace(c):
			i++
		case c == '/' && i+1 < n && r[i+1] == '/':
			for i < n && r[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && r[i+1] == '*':
			i += 2
			for i < n && !(r[i] == '*' && i+1 < n && r[i+1] == '/') {
				i++
			}
			i += 2
		case c == '\'' || c == '"':
			var b strings.Builder
			i++
			for i < n && r[i] != c && r[i] != '\n' {
				if r[i] == '\\' && i+1 < n {
					i++
				}
				b.WriteRune(r[i])
				i++
			}
			i++
			out = append(out, jsTok{jsStr, b.String()})
		case c == '`':
			var b strings.Builder
			i++
			plain := true
			for depth := 0; i < n && (depth > 0 || r[i] != '`'); i++ {
				switch {
				case r[i] == '\\' && i+1 < n:
					i++
				case r[i] == '$' && i+1 < n && r[i+1] == '{':
					plain = false
					depth++
					i++
					continue
				case r[i] == '}' && depth > 0:
					depth--
				}
				b.WriteRune(r[i])
			}
			i++
			k := jsStr
			if !plain {
				k = jsOther
			}
			out = append(out, jsTok{k, b.String()})
		case word(c):
			j := i
			for j < n && word(r[j]) {
				j++
			}
			k := jsIdent
			if unicode.IsDigit(c) {
				k = jsOther
			}
			out = append(out, jsTok{k, string(r[i:j])})
			i = j
		default:
			s := string(c)
			for _, op := range []string{"...", "===", "!==", "&&", "||", "=>", "==", "!=", "??", "?.", ">=", "<="} {
				if strings.HasPrefix(string(r[i:min(n, i+3)]), op) {
					s = op
					break
				}
			}
			out = append(out, jsTok{jsPunct, s})
			i += len(s)
			if len(s) != len([]rune(s)) { // one character of more than one byte
				i += 1 - len(s)
			}
		}
	}
	return out
}

// menuCond is one condition around a row: the tokens of an expression, or its opposite.
type menuCond struct {
	lo, hi int
	not    bool
}

type menuCtx struct {
	conds     []menuCond
	section   string
	internal  bool   // the section is internal as a whole
	container string // the variable the rows are collected in
}

func (c menuCtx) with(k menuCond) menuCtx {
	c.conds = append(append([]menuCond{}, c.conds...), k)
	return c
}

type menuRow struct {
	page menuPage
	ctx  menuCtx
}

type menuReader struct {
	t      []jsTok
	match  []int // the closing bracket of an opening one
	consts map[string][2]int
	uses   map[string][]menuCtx // a variable with rows → the sections it is put in
	rows   []menuRow
	hidden map[string]bool
	depth  int
}

func (m *menuReader) is(i int, s string) bool {
	return i >= 0 && i < len(m.t) && m.t[i].kind == jsPunct && m.t[i].s == s
}
func (m *menuReader) word(i int, s string) bool {
	return i >= 0 && i < len(m.t) && m.t[i].kind == jsIdent && m.t[i].s == s
}

var hiddenNameRe = regexp.MustCompile(`(?i)hidden`)

// readMenu lists the pages of a menu file.
func readMenu(src string) []menuPage {
	m := &menuReader{t: jsTokens(src), consts: map[string][2]int{}, uses: map[string][]menuCtx{}, hidden: map[string]bool{}}
	m.match = make([]int, len(m.t))
	var stack []int
	for i, t := range m.t {
		m.match[i] = len(m.t) - 1 // an unclosed one runs to the end
		if t.kind != jsPunct {
			continue
		}
		switch t.s {
		case "(", "[", "{":
			stack = append(stack, i)
		case ")", "]", "}":
			if len(stack) > 0 {
				m.match[stack[len(stack)-1]] = i
				stack = stack[:len(stack)-1]
			}
		}
	}
	m.walk(0, len(m.t), menuCtx{})

	byID := map[string]int{}
	alts := map[string][][]menuCond{}
	out := []menuPage{}
	for _, r := range m.rows {
		p, ctx := r.page, r.ctx
		if u := m.uses[ctx.container]; ctx.container != "" && ctx.section == "" && len(u) > 0 {
			ctx.section, ctx.internal = u[0].section, u[0].internal
			ctx.conds = append(append([]menuCond{}, u[0].conds...), ctx.conds...)
		}
		if m.hidden[p.ID] {
			continue
		}
		p.Section = ctx.section
		p.Internal = p.Internal || ctx.internal
		if i, ok := byID[p.ID]; ok { // the same page in another branch: shown when either is
			out[i].Internal = out[i].Internal && p.Internal
		} else {
			byID[p.ID] = len(out)
			out = append(out, p)
		}
		alts[p.ID] = append(alts[p.ID], ctx.conds)
	}
	for i := range out {
		out[i].Who, out[i].Why = m.audience(alts[out[i].ID])
	}
	return out
}

// next answers the first position from i (before hi) of one of the marks, outside brackets; hi when there is none.
func (m *menuReader) next(i, hi int, marks ...string) int {
	for ; i < hi; i++ {
		if m.t[i].kind != jsPunct {
			continue
		}
		for _, s := range marks {
			if m.t[i].s == s {
				return i
			}
		}
		if s := m.t[i].s; s == "(" || s == "[" || s == "{" {
			i = m.match[i]
		}
	}
	return hi
}

// exprStart answers where the expression ending before i begins.
func (m *menuReader) exprStart(lo, i int) int {
	depth := 0
	for j := i - 1; j >= lo; j-- {
		t := m.t[j]
		if t.kind == jsIdent && depth == 0 && t.s == "return" {
			return j + 1
		}
		if t.kind != jsPunct {
			continue
		}
		switch t.s {
		case ")", "]", "}":
			depth++
		case "(", "[", "{":
			if depth == 0 {
				return j + 1
			}
			depth--
		case ",", ";", "=", ":", "?", "...", "=>":
			if depth == 0 {
				return j + 1
			}
		}
	}
	return lo
}

func (m *menuReader) walk(lo, hi int, ctx menuCtx) {
	if m.depth > 200 {
		return
	}
	m.depth++
	defer func() { m.depth-- }()
	for i := lo; i < hi; {
		t := m.t[i]
		switch {
		case t.kind == jsIdent && t.s == "if" && m.is(i+1, "("):
			cond := menuCond{lo: i + 2, hi: m.match[i+1]}
			yes := cond.hi + 1
			end := m.next(yes, hi, ";")
			leaves := m.word(yes, "return")
			if m.is(yes, "{") {
				end = m.match[yes]
				for j := yes + 1; j < end; j++ {
					if m.is(j, "{") || m.is(j, "(") || m.is(j, "[") {
						j = m.match[j]
					} else if m.word(j, "return") {
						leaves = true
					}
				}
			}
			m.walk(yes, min(end, hi), ctx.with(cond))
			i = end + 1
			no := cond
			no.not = true
			if m.word(i, "else") {
				end = m.next(i+1, hi, ";")
				if m.is(i+1, "{") {
					end = m.match[i+1]
				} else if m.word(i+1, "if") && m.is(i+2, "(") && m.is(m.match[i+2]+1, "{") {
					end = m.match[m.match[i+2]+1]
				}
				m.walk(i+1, min(end+1, hi), ctx.with(no))
				i = end + 1
			} else if leaves { // what follows runs only when it didn't return
				ctx = ctx.with(no)
			}
		case t.kind == jsIdent && (t.s == "const" || t.s == "let") && i+1 < hi && m.t[i+1].kind == jsIdent:
			name := m.t[i+1].s
			end := m.next(i, hi, ";")
			from := m.next(i, end, "=")
			if from == end {
				i = end + 1
				continue
			}
			m.consts[name] = [2]int{from + 1, end}
			if hiddenNameRe.MatchString(name) {
				for j := from; j < end; j++ {
					if m.t[j].kind == jsStr {
						m.hidden[m.t[j].s] = true
					}
				}
			}
			in := ctx
			in.container = name
			m.walk(from+1, end, in)
			i = end + 1
		case m.is(i, "?") && !m.is(i+1, ":"):
			colon, nested := hi, 0
			for j := i + 1; j < hi; j++ {
				if m.is(j, "(") || m.is(j, "[") || m.is(j, "{") {
					j = m.match[j]
				} else if m.is(j, "?") {
					nested++
				} else if m.is(j, ":") {
					if nested == 0 {
						colon = j
						break
					}
					nested--
				} else if m.is(j, ",") || m.is(j, ";") {
					break
				}
			}
			if colon == hi { // not a choice between two (a type)
				i++
				continue
			}
			cond := menuCond{lo: m.exprStart(lo, i), hi: i}
			end := m.next(colon+1, hi, ",", ";")
			m.walk(i+1, colon, ctx.with(cond))
			cond.not = true
			m.walk(colon+1, end, ctx.with(cond))
			i = end
		case m.is(i, "&&") && (m.is(i+1, "[") || m.is(i+1, "{")):
			end := m.match[i+1]
			m.walk(i+1, min(end+1, hi), ctx.with(menuCond{lo: m.exprStart(lo, i), hi: i}))
			i = end + 1
		case m.is(i, "...") && i+1 < hi && m.t[i+1].kind == jsIdent && ctx.section != "" && !m.is(i+2, ".") && !m.is(i+2, "("):
			m.uses[m.t[i+1].s] = append(m.uses[m.t[i+1].s], ctx)
			i += 2
		case m.is(i, "{"):
			m.object(i, ctx)
			i = m.match[i] + 1
		case m.is(i, "[") || m.is(i, "("):
			m.walk(i+1, m.match[i], ctx)
			i = m.match[i] + 1
		default:
			i++
		}
	}
}

// object reads an object literal: a page, a section with pages, or anything else (looked into).
func (m *menuReader) object(at int, ctx menuCtx) {
	lo, hi := at+1, m.match[at]
	str := map[string]string{}
	val := map[string][2]int{}
	for i := lo; i < hi; {
		end := m.next(i, hi, ",", ";")
		if (m.t[i].kind == jsIdent || m.t[i].kind == jsStr) && m.is(i+1, ":") && i+2 < end {
			k := m.t[i].s
			val[k] = [2]int{i + 2, end}
			if m.t[i+2].kind == jsStr && (i+3 == end || m.word(i+3, "as")) {
				str[k] = m.t[i+2].s
			}
		}
		i = end + 1
	}
	first := func(keys ...string) string {
		for _, k := range keys {
			if str[k] != "" {
				return str[k]
			}
		}
		return ""
	}
	yes := func(k string) bool { v, ok := val[k]; return ok && m.word(v[0], "true") }
	for _, k := range []string{"items", "children", "pages"} {
		v, ok := val[k]
		if !ok {
			continue
		}
		in := ctx
		if name := first("header", "label", "title", "name"); name != "" {
			in.section = name
		}
		in.internal = ctx.internal || yes("internal") || str["slot"] == "internal"
		if m.t[v[0]].kind == jsIdent && v[0]+1 == v[1] {
			m.uses[m.t[v[0]].s] = append(m.uses[m.t[v[0]].s], in)
			return
		}
		m.walk(v[0], v[1], in)
		return
	}
	label, path := first("label", "title", "name"), first("path", "href", "to", "url", "plannedPath")
	id := first("id", "key")
	if label != "" && (id != "" || path != "") {
		if id == "" {
			id = path
		}
		p := menuPage{ID: id, Label: label, Path: path, Internal: yes("internal")}
		if v, ok := val["implemented"]; ok && m.word(v[0], "false") {
			p.Soon = true
		}
		for j := lo; j < hi; j++ {
			if m.t[j].kind == jsStr {
				p.strs = append(p.strs, m.t[j].s)
			}
		}
		m.rows = append(m.rows, menuRow{page: p, ctx: ctx})
		return
	}
	m.walk(lo, hi, ctx)
}

// ---------- who sees it ----------

type boolExpr func(v map[string]bool) bool

const adminAtom = "\x00admin"

var adminNameRe = regexp.MustCompile(`(?i)^(is_?)?admin$`)

// expr turns a condition into boolean logic; what it can't look into stays a name of its own.
func (m *menuReader) expr(lo, hi, depth int, atoms map[string]bool) boolExpr {
	for lo < hi && m.is(lo, "(") && m.match[lo] == hi-1 {
		lo, hi = lo+1, hi-1
	}
	for _, op := range []string{"||", "&&"} { // || binds weaker
		if at := m.next(lo, hi, op); at < hi {
			a, b := m.expr(lo, at, depth, atoms), m.expr(at+1, hi, depth, atoms)
			if op == "||" {
				return func(v map[string]bool) bool { return a(v) || b(v) }
			}
			return func(v map[string]bool) bool { return a(v) && b(v) }
		}
	}
	if m.is(lo, "!") {
		a := m.expr(lo+1, hi, depth, atoms)
		return func(v map[string]bool) bool { return !a(v) }
	}
	if lo+1 == hi && m.t[lo].kind == jsIdent {
		switch m.t[lo].s {
		case "true":
			return func(map[string]bool) bool { return true }
		case "false", "undefined", "null":
			return func(map[string]bool) bool { return false }
		}
		if c, ok := m.consts[m.t[lo].s]; ok && depth < 8 && m.boolean(c) {
			return m.expr(c[0], c[1], depth+1, atoms)
		}
	}
	// "are there any rows": the rows' own conditions say when
	if hi > lo+2 && m.t[lo].kind == jsIdent && m.is(lo+1, ".") && m.word(lo+2, "length") {
		return func(map[string]bool) bool { return true }
	}
	var b strings.Builder
	for i := lo; i < hi; i++ {
		b.WriteString(m.t[i].s)
	}
	name := b.String()
	if name == "" {
		return func(map[string]bool) bool { return true }
	}
	if adminNameRe.MatchString(name[strings.LastIndex(name, ".")+1:]) {
		name = adminAtom
	}
	atoms[name] = true
	return func(v map[string]bool) bool { return v[name] }
}

// boolean: the variable is plain logic over names (not rows, not a value worked out elsewhere).
func (m *menuReader) boolean(c [2]int) bool {
	for i := c[0]; i < c[1]; i++ {
		t := m.t[i]
		if t.kind == jsPunct && t.s != "(" && t.s != ")" && t.s != "&&" && t.s != "||" && t.s != "!" && t.s != "." {
			return false
		}
		if t.kind == jsStr || t.kind == jsOther || (t.kind == jsIdent && m.is(i+1, "(")) {
			return false
		}
	}
	return c[1] > c[0]
}

// audience works out who sees a page shown under any of the sets of conditions.
func (m *menuReader) audience(alts [][]menuCond) (string, []string) {
	atoms := map[string]bool{}
	var sets [][]boolExpr
	for _, conds := range alts {
		var all []boolExpr
		for _, c := range conds {
			e, not := m.expr(c.lo, c.hi, 0, atoms), c.not
			all = append(all, func(v map[string]bool) bool { return e(v) != not })
		}
		sets = append(sets, all)
	}
	shown := func(v map[string]bool) bool {
	next:
		for _, all := range sets {
			for _, e := range all {
				if !e(v) {
					continue next
				}
			}
			return true
		}
		return false
	}
	var names []string
	for a := range atoms {
		if a != adminAtom {
			names = append(names, a)
		}
	}
	sort.Strings(names)
	if len(names) > 12 {
		return "some", names[:12]
	}
	// every combination, for somebody who is (not) an admin
	try := func(admin bool) (any, all bool, why []string) {
		all = true
		v := map[string]bool{adminAtom: admin}
		matters := map[string]bool{}
		for bits := 0; bits < 1<<len(names); bits++ {
			for i, n := range names {
				v[n] = bits&(1<<i) != 0
			}
			on := shown(v)
			any, all = any || on, all && on
			for _, n := range names {
				v[n] = !v[n]
				if shown(v) != on {
					matters[n] = true
				}
				v[n] = !v[n]
			}
		}
		why = []string{}
		for _, n := range names {
			if matters[n] {
				why = append(why, n)
			}
		}
		return any, all, why
	}
	anyUser, allUsers, why := try(false)
	if !anyUser {
		_, _, why = try(true)
		return "admins", why
	}
	if allUsers {
		return "everyone", []string{}
	}
	return "some", why
}
