// Package manifest finds FiveM resources on disk and reads their manifests
// (fxmanifest.lua, or the legacy __resource.lua) as plain text.
//
// Lua is never executed. The parser only recognizes the literal call forms
// FXServer's manifest loader turns into metadata, and reports anything it
// cannot read statically as an Issue instead of guessing.
//
// How FXServer turns a manifest into metadata (citizenfx/fivem,
// data/shared/citizen/scripting/resource_init.lua): every unknown global is a
// function that takes one value. A string value is stored under the global's
// name. A table value is stored entry by entry (ipairs, so only the array
// part) under the name with one trailing "s" removed. The function returns a
// second function whose argument is stored as "<key>_extra", which is how
// `dependency 'x' { ... }` style chaining works.
//
// Dependencies are read from the keys "dependency" and "dependencie"
// (code/components/citizen-resources-core/src/ResourceDependencyLoader.cpp).
// So `dependency 'a'`, `dependency { 'a' }`, and `dependencies { 'a' }` all
// declare a dependency, while `dependencies 'a'` stores the key
// "dependencies", which FXServer never reads.
package manifest

import (
	"fmt"
	"strings"
)

// Issue codes for problems inside a single manifest.
const (
	// CodeParseError: the file is not well-formed (unterminated string or
	// comment, unbalanced brackets or blocks). Directives are best-effort.
	CodeParseError = "parse_error"
	// CodeNonLiteral: a directive argument is not a literal string or table
	// of strings, so its value cannot be known without running Lua.
	CodeNonLiteral = "non_literal"
	// CodeIgnoredDirective: a form FXServer accepts syntactically but never
	// reads, such as `dependencies 'a'`.
	CodeIgnoredDirective = "ignored_directive"
	// CodeConditional: a directive inside an if/loop block. It is counted.
	CodeConditional = "conditional_directive"
	// CodeInFunction: a directive inside a function body. It is not counted,
	// because nothing proves the function runs.
	CodeInFunction = "directive_in_function"
)

// Issue is one problem found while reading a manifest.
type Issue struct {
	Line    int
	Code    string
	Message string
}

// Directives is what fx-repro needs from one manifest.
type Directives struct {
	// Dependencies holds every value FXServer would store under
	// "dependency" or "dependencie", in source order. Values starting with
	// "/" (such as "/server:5848" or "/onesync") are FXServer constraints,
	// not resource names; the graph package separates them.
	Dependencies []string
	// Provides holds every "provide" value (`provide 'x'`, `provides {..}`).
	Provides []string
	Issues   []Issue
}

// metadata keys fx-repro reads, after resource_init.lua's "s" stripping.
var (
	dependencyKeys = map[string]bool{"dependency": true, "dependencie": true}
	provideKeys    = map[string]bool{"provide": true}
	// directiveNames are globals that can produce one of the keys above with
	// some argument type. Others are ignored entirely.
	directiveNames = map[string]bool{
		"dependency": true, "dependencys": true, "dependencie": true, "dependencies": true,
		"provide": true, "provides": true,
	}
)

var luaKeywords = map[string]bool{
	"and": true, "break": true, "do": true, "else": true, "elseif": true, "end": true,
	"false": true, "for": true, "function": true, "goto": true, "if": true, "in": true,
	"local": true, "nil": true, "not": true, "or": true, "repeat": true, "return": true,
	"then": true, "true": true, "until": true, "while": true,
}

type block struct {
	kind string // function, if, do, repeat
	line int
}

type parser struct {
	toks   []token
	i      int
	blocks []block
	out    Directives
}

// Parse extracts dependency and provide directives from manifest source.
// It never fails: problems are returned in Directives.Issues.
func Parse(src []byte) Directives {
	toks, issues, truncated := lex(string(src))
	p := &parser{toks: toks}
	p.out.Issues = issues
	p.run()
	// After the lexer stops early, structural complaints are only noise.
	if !truncated {
		p.checkBrackets()
		for _, b := range p.blocks {
			p.issue(b.line, CodeParseError, "%q block is never closed", b.kind)
		}
	}
	return p.out
}

func (p *parser) cur() token { return p.toks[p.i] }

func (p *parser) at(i int) token {
	if i < 0 {
		return token{kind: tokEOF}
	}
	if i < len(p.toks) {
		return p.toks[i]
	}
	return p.toks[len(p.toks)-1]
}

func (p *parser) issue(line int, code, format string, args ...any) {
	p.out.Issues = append(p.out.Issues, Issue{Line: line, Code: code, Message: fmt.Sprintf(format, args...)})
}

func isPunct(t token, s string) bool { return t.kind == tokPunct && t.text == s }

func (p *parser) run() {
	for p.cur().kind != tokEOF {
		t := p.cur()
		if t.kind != tokName {
			p.i++
			continue
		}
		switch t.text {
		case "function":
			p.blocks = append(p.blocks, block{"function", t.line})
			p.i++
			p.skipFunctionHead()
			continue
		case "if", "do", "repeat":
			p.blocks = append(p.blocks, block{t.text, t.line})
		case "end":
			p.closeBlock(t, "function", "if", "do")
		case "until":
			p.closeBlock(t, "repeat")
		default:
			prev := p.at(p.i - 1)
			field := isPunct(prev, ".") || isPunct(prev, ":")
			if !luaKeywords[t.text] && !field && directiveNames[t.text] {
				p.directive()
				continue
			}
		}
		p.i++
	}
}

// skipFunctionHead moves past an optional function name and its parameter
// list, so `function dependency(x)` is not read as a call.
func (p *parser) skipFunctionHead() {
	if p.cur().kind == tokName {
		p.i++
		for (isPunct(p.cur(), ".") || isPunct(p.cur(), ":")) && p.at(p.i+1).kind == tokName {
			p.i += 2
		}
	}
	if isPunct(p.cur(), "(") {
		p.skipBalanced()
	}
}

func (p *parser) closeBlock(t token, kinds ...string) {
	if len(p.blocks) == 0 {
		p.issue(t.line, CodeParseError, "%q without an open block", t.text)
		return
	}
	top := p.blocks[len(p.blocks)-1]
	for _, k := range kinds {
		if top.kind == k {
			p.blocks = p.blocks[:len(p.blocks)-1]
			return
		}
	}
	p.issue(t.line, CodeParseError, "%q does not close the %q block opened on line %d", t.text, top.kind, top.line)
	p.blocks = p.blocks[:len(p.blocks)-1]
}

// value is one argument entry: a literal string, or a description of
// something that is not one.
type value struct {
	text    string
	literal bool
	line    int
}

// directive handles a directive name at p.i that may be called with a
// string, a table, or a parenthesized argument list.
func (p *parser) directive() {
	name := p.cur()
	p.i++
	arg := p.cur()

	var vals []value
	isTable := false
	switch {
	case arg.kind == tokString:
		vals = []value{{text: arg.text, literal: true, line: arg.line}}
		p.i++
	case isPunct(arg, "{"):
		vals = p.table()
		isTable = true
	case isPunct(arg, "("):
		vals, isTable = p.parenArg()
	default:
		// Not a call: an assignment, a comparison, a bare reference.
		return
	}
	p.skipExtra()

	key := name.text
	if isTable && strings.HasSuffix(key, "s") {
		key = key[:len(key)-1]
	}

	var into *[]string
	switch {
	case dependencyKeys[key]:
		into = &p.out.Dependencies
	case provideKeys[key]:
		into = &p.out.Provides
	default:
		form := "a string"
		if isTable {
			form = "a table"
		}
		hint := ""
		switch name.text {
		case "dependencies":
			hint = "; use dependency '...' or dependencies { '...' }"
		case "provides":
			hint = "; use provide '...' or provides { '...' }"
		}
		p.issue(name.line, CodeIgnoredDirective, "%s called with %s is stored as %q, which FXServer does not read%s", name.text, form, key, hint)
		return
	}

	if p.insideFunction() {
		p.issue(name.line, CodeInFunction, "%s inside a function body is not counted", name.text)
		return
	}
	if len(p.blocks) > 0 {
		p.issue(name.line, CodeConditional, "%s inside a %q block is counted as if it always runs", name.text, p.blocks[len(p.blocks)-1].kind)
	}
	for _, v := range vals {
		if !v.literal {
			p.issue(v.line, CodeNonLiteral, "%s: %s is not a literal string; skipped", name.text, v.text)
			continue
		}
		*into = append(*into, v.text)
	}
}

func (p *parser) insideFunction() bool {
	for _, b := range p.blocks {
		if b.kind == "function" {
			return true
		}
	}
	return false
}

// table parses a table constructor at p.i ("{") and returns its array part.
// Keyed fields (k = v, [k] = v) are skipped, as ipairs would skip them.
func (p *parser) table() []value {
	p.i++
	var vals []value
	for {
		t := p.cur()
		if t.kind == tokEOF {
			return vals // unbalanced; checkBrackets reports it
		}
		if isPunct(t, "}") {
			p.i++
			return vals
		}
		start := p.i
		p.skipTo(",", ";", "}")
		field := p.toks[start:p.i]
		switch {
		case len(field) == 0:
			if !isPunct(p.cur(), ",") && !isPunct(p.cur(), ";") {
				return vals // stray closer; checkBrackets reports it
			}
		case len(field) == 1 && field[0].kind == tokString:
			vals = append(vals, value{text: field[0].text, literal: true, line: field[0].line})
		case len(field) >= 2 && field[0].kind == tokName && isPunct(field[1], "="):
			// keyed field
		case isPunct(field[0], "["):
			// [expr] = value
		default:
			vals = append(vals, value{text: describe(field), line: field[0].line})
		}
		if isPunct(p.cur(), ",") || isPunct(p.cur(), ";") {
			p.i++
		}
	}
}

// parenArg parses `( arg [, more...] )` at p.i. Only the first argument
// reaches the directive; FXServer's function takes one value.
func (p *parser) parenArg() ([]value, bool) {
	open := p.cur()
	p.i++
	start := p.i
	var vals []value
	isTable := false

	if isPunct(p.cur(), "{") {
		vals = p.table()
		isTable = true
		if !isPunct(p.cur(), ",") && !isPunct(p.cur(), ")") {
			// `({ ... } .. x)` or similar: not a plain table.
			p.skipTo(",", ")")
			vals = []value{{text: describe(p.toks[start:p.i]), line: open.line}}
			isTable = false
		}
	} else {
		p.skipTo(",", ")")
		arg := p.toks[start:p.i]
		switch {
		case len(arg) == 1 && arg[0].kind == tokString:
			vals = []value{{text: arg[0].text, literal: true, line: arg[0].line}}
		case len(arg) == 0:
			vals = []value{{text: "no argument", line: open.line}}
		default:
			vals = []value{{text: describe(arg), line: arg[0].line}}
		}
	}
	// skip any further arguments and the closing parenthesis
	for p.cur().kind != tokEOF && !isPunct(p.cur(), ")") {
		if isPunct(p.cur(), ",") {
			p.i++
		}
		p.skipTo(",", ")")
	}
	if isPunct(p.cur(), ")") {
		p.i++
	}
	return vals, isTable
}

// skipExtra skips the optional chained argument (`dependency 'a' { ... }`),
// which FXServer stores as "<key>_extra".
func (p *parser) skipExtra() {
	t := p.cur()
	switch {
	case t.kind == tokString:
		p.i++
	case isPunct(t, "{") || isPunct(t, "("):
		p.skipBalanced()
	}
}

var openers = map[string]string{"(": ")", "{": "}", "[": "]"}

// skipTo advances to the first of the given punctuation at bracket depth 0,
// or to a closer that would end the enclosing group, or EOF.
func (p *parser) skipTo(stops ...string) {
	for {
		t := p.cur()
		if t.kind == tokEOF {
			return
		}
		if t.kind == tokPunct {
			for _, s := range stops {
				if t.text == s {
					return
				}
			}
			if _, ok := openers[t.text]; ok {
				p.skipBalanced()
				continue
			}
			if t.text == ")" || t.text == "}" || t.text == "]" {
				return
			}
		}
		p.i++
	}
}

// skipBalanced moves past the bracket group that starts at p.i.
func (p *parser) skipBalanced() {
	depth := 0
	for p.cur().kind != tokEOF {
		t := p.cur()
		p.i++
		if t.kind != tokPunct {
			continue
		}
		if _, ok := openers[t.text]; ok {
			depth++
		} else if t.text == ")" || t.text == "}" || t.text == "]" {
			depth--
			if depth == 0 {
				return
			}
		}
	}
}

// checkBrackets reports the first unbalanced (), {}, or [].
func (p *parser) checkBrackets() {
	var stack []token
	for _, t := range p.toks {
		if t.kind != tokPunct {
			continue
		}
		if _, ok := openers[t.text]; ok {
			stack = append(stack, t)
			continue
		}
		if t.text != ")" && t.text != "}" && t.text != "]" {
			continue
		}
		if len(stack) == 0 {
			p.issue(t.line, CodeParseError, "unexpected %q", t.text)
			return
		}
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if openers[top.text] != t.text {
			p.issue(t.line, CodeParseError, "%q does not match %q on line %d", t.text, top.text, top.line)
			return
		}
	}
	if len(stack) > 0 {
		top := stack[len(stack)-1]
		p.issue(top.line, CodeParseError, "%q is never closed", top.text)
	}
}

// describe renders a short, single-line view of tokens for messages.
func describe(toks []token) string {
	var b strings.Builder
	for i, t := range toks {
		if i > 0 {
			b.WriteByte(' ')
		}
		switch t.kind {
		case tokString:
			fmt.Fprintf(&b, "%q", t.text)
		case tokHash:
			b.WriteString("`" + t.text + "`")
		default:
			b.WriteString(t.text)
		}
		if b.Len() > 60 {
			return "expression " + b.String()[:60] + "..."
		}
	}
	return "expression " + b.String()
}
