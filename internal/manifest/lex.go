package manifest

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// tokKind is the class of a lexed token.
type tokKind int

const (
	tokEOF tokKind = iota
	tokName
	tokString // '...', "...", or [[...]]; value is the decoded text
	tokHash   // `...` (CfxLua compile-time hash); never a resource name
	tokNumber
	tokPunct
)

type token struct {
	kind tokKind
	text string // name, punctuation, number text, or decoded string value
	line int
}

// lexer is a read-only tokenizer for the subset of Lua 5.4 syntax a manifest
// needs: names, strings, numbers, punctuation, and comments. It never
// evaluates anything. Problems that make the rest of the file unreadable
// (an unterminated string or comment) stop the lexer; the tokens read so far
// are kept so the caller can still report what it saw.
type lexer struct {
	src       string
	pos       int
	line      int
	tokens    []token
	issues    []Issue
	truncated bool // stopped before the end of the input
}

// utf8BOM is stripped from the start of a manifest; Windows editors add it.
const utf8BOM = "\xef\xbb\xbf"

func lex(src string) ([]token, []Issue, bool) {
	src = strings.TrimPrefix(src, utf8BOM)
	l := &lexer{src: src, line: 1}
	l.run()
	l.tokens = append(l.tokens, token{kind: tokEOF, line: l.line})
	return l.tokens, l.issues, l.truncated
}

func (l *lexer) errorf(line int, format string, args ...any) {
	l.issues = append(l.issues, Issue{Line: line, Code: CodeParseError, Message: fmt.Sprintf(format, args...)})
}

func (l *lexer) peek(off int) byte {
	if l.pos+off < len(l.src) {
		return l.src[l.pos+off]
	}
	return 0
}

func (l *lexer) emit(kind tokKind, text string, line int) {
	l.tokens = append(l.tokens, token{kind: kind, text: text, line: line})
}

var simpleEscapes = map[byte]byte{'a': '\a', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v', '\\': '\\', '"': '"', '\'': '\''}

var multiPunct = []string{"...", "..", "==", "~=", "<=", ">=", "//", "::", "<<", ">>"}

func (l *lexer) run() {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\n':
			l.line++
			l.pos++
		case c == ' ' || c == '\t' || c == '\r' || c == '\v' || c == '\f':
			l.pos++
		case c == '-' && l.peek(1) == '-':
			if !l.comment() {
				l.truncated = true
				return
			}
		case c == '[' && (l.peek(1) == '[' || l.peek(1) == '='):
			start := l.line
			if level, ok := l.longOpen(); ok {
				s, ok := l.longBody(level)
				if !ok {
					l.errorf(start, "unfinished long string starting here")
					l.truncated = true
					return
				}
				l.emit(tokString, s, start)
			} else {
				l.emit(tokPunct, "[", start)
				l.pos++
			}
		case c == '\'' || c == '"':
			if !l.shortString(c) {
				l.truncated = true
				return
			}
		case c == '`':
			start := l.line
			end := strings.IndexAny(l.src[l.pos+1:], "`\n")
			if end < 0 || l.src[l.pos+1+end] != '`' {
				l.errorf(start, "unfinished backtick string")
				l.truncated = true
				return
			}
			l.emit(tokHash, l.src[l.pos+1:l.pos+1+end], start)
			l.pos += end + 2
		case isNameStart(c):
			start := l.pos
			for l.pos < len(l.src) && isNameChar(l.src[l.pos]) {
				l.pos++
			}
			l.emit(tokName, l.src[start:l.pos], l.line)
		case isDigit(c) || (c == '.' && isDigit(l.peek(1))):
			l.number()
		default:
			l.punct()
		}
	}
}

// comment consumes "--" plus a line comment or a long comment --[==[ ... ]==].
func (l *lexer) comment() bool {
	start := l.line
	l.pos += 2
	if l.peek(0) == '[' {
		save := l.pos
		if level, ok := l.longOpen(); ok {
			if _, ok := l.longBody(level); !ok {
				l.errorf(start, "unfinished long comment starting here")
				return false
			}
			return true
		}
		l.pos = save
	}
	if i := strings.IndexByte(l.src[l.pos:], '\n'); i >= 0 {
		l.pos += i // the newline itself is counted by run
	} else {
		l.pos = len(l.src)
	}
	return true
}

// longOpen reads "[" "="* "[" and returns the level. On failure it does not
// move the position.
func (l *lexer) longOpen() (int, bool) {
	p := l.pos + 1
	level := 0
	for p < len(l.src) && l.src[p] == '=' {
		level++
		p++
	}
	if p < len(l.src) && l.src[p] == '[' {
		l.pos = p + 1
		return level, true
	}
	return 0, false
}

// longBody reads up to the matching "]" "="*level "]" and returns the text.
// Like Lua, a newline right after the opening bracket is dropped.
func (l *lexer) longBody(level int) (string, bool) {
	if l.peek(0) == '\r' || l.peek(0) == '\n' {
		first := l.peek(0)
		l.pos++
		if (l.peek(0) == '\r' || l.peek(0) == '\n') && l.peek(0) != first {
			l.pos++
		}
		l.line++
	}
	closer := "]" + strings.Repeat("=", level) + "]"
	i := strings.Index(l.src[l.pos:], closer)
	if i < 0 {
		l.line += strings.Count(l.src[l.pos:], "\n")
		l.pos = len(l.src)
		return "", false
	}
	body := l.src[l.pos : l.pos+i]
	l.line += strings.Count(body, "\n")
	l.pos += i + len(closer)
	return body, true
}

func (l *lexer) shortString(quote byte) bool {
	start := l.line
	l.pos++
	var b strings.Builder
	for {
		if l.pos >= len(l.src) {
			l.errorf(start, "unfinished string starting here")
			return false
		}
		c := l.src[l.pos]
		switch c {
		case quote:
			l.pos++
			l.emit(tokString, b.String(), start)
			return true
		case '\n', '\r':
			l.errorf(start, "unfinished string starting here")
			return false
		case '\\':
			l.pos++
			l.escape(&b)
		default:
			b.WriteByte(c)
			l.pos++
		}
	}
}

// escape decodes one escape sequence after a backslash.
func (l *lexer) escape(b *strings.Builder) {
	c := l.peek(0)
	switch {
	case simpleEscapes[c] != 0:
		b.WriteByte(simpleEscapes[c])
		l.pos++
	case c == '\n' || c == '\r':
		b.WriteByte('\n')
		l.pos++
		if n := l.peek(0); (n == '\n' || n == '\r') && n != c {
			l.pos++
		}
		l.line++
	case c == 'z':
		l.pos++
		for l.pos < len(l.src) && strings.IndexByte(" \t\r\n\v\f", l.src[l.pos]) >= 0 {
			if l.src[l.pos] == '\n' {
				l.line++
			}
			l.pos++
		}
	case c == 'x':
		if l.pos+2 < len(l.src) {
			if v, err := strconv.ParseUint(l.src[l.pos+1:l.pos+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				l.pos += 3
				return
			}
		}
		l.errorf(l.line, "invalid hexadecimal escape")
		l.pos++
	case c == 'u' && l.peek(1) == '{':
		end := strings.IndexByte(l.src[l.pos:], '}')
		if end > 2 {
			if v, err := strconv.ParseUint(l.src[l.pos+2:l.pos+end], 16, 32); err == nil && v <= utf8.MaxRune {
				b.WriteRune(rune(v))
				l.pos += end + 1
				return
			}
		}
		l.errorf(l.line, "invalid unicode escape")
		l.pos++
	case isDigit(c):
		n := 0
		for i := 0; i < 3 && isDigit(l.peek(0)); i++ {
			n = n*10 + int(l.peek(0)-'0')
			l.pos++
		}
		if n > 255 {
			l.errorf(l.line, "decimal escape too large")
		}
		b.WriteByte(byte(n))
	case c == 0:
		// end of input; shortString reports it
	default:
		l.errorf(l.line, "invalid escape sequence \\%c", c)
		b.WriteByte(c)
		l.pos++
	}
}

func (l *lexer) number() {
	start := l.pos
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if isNameChar(c) || c == '.' {
			l.pos++
			continue
		}
		if (c == '+' || c == '-') && l.pos > start && strings.IndexByte("eEpP", l.src[l.pos-1]) >= 0 {
			l.pos++
			continue
		}
		break
	}
	l.emit(tokNumber, l.src[start:l.pos], l.line)
}

func (l *lexer) punct() {
	for _, p := range multiPunct {
		if strings.HasPrefix(l.src[l.pos:], p) {
			l.emit(tokPunct, p, l.line)
			l.pos += len(p)
			return
		}
	}
	// Unknown bytes (CfxLua extensions such as "?." or "+=", stray UTF-8)
	// become single-byte punctuation. Validating Lua is not this package's job.
	l.emit(tokPunct, l.src[l.pos:l.pos+1], l.line)
	l.pos++
}

func isNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isNameChar(c byte) bool { return isNameStart(c) || isDigit(c) }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
