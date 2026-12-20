package steam

import (
	"fmt"
	"strings"
)

type vdfTokenKind int

const (
	tokString vdfTokenKind = iota
	tokLBrace
	tokRBrace
)

type vdfToken struct {
	kind  vdfTokenKind
	start int
	end   int
	value string
}

type vdfLexer struct {
	src       string
	pos       int
	hasPeeked bool
	peekTok   vdfToken
	peekOK    bool
	peekErr   error
}

func newVDFLexer(src string) *vdfLexer {
	return &vdfLexer{src: src}
}

func (l *vdfLexer) peek() (vdfToken, bool, error) {
	if !l.hasPeeked {
		l.peekTok, l.peekOK, l.peekErr = l.scanNext()
		l.hasPeeked = true
	}
	return l.peekTok, l.peekOK, l.peekErr
}

func (l *vdfLexer) next() (vdfToken, bool, error) {
	if l.hasPeeked {
		l.hasPeeked = false
		return l.peekTok, l.peekOK, l.peekErr
	}
	return l.scanNext()
}

func (l *vdfLexer) scanNext() (vdfToken, bool, error) {
	src := l.src
	n := len(src)
	i := l.pos

	for i < n {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		// Skip UTF-8 BOM at file start.
		if i == 0 && n >= 3 && src[0] == 0xEF && src[1] == 0xBB && src[2] == 0xBF {
			i += 3
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		// Skip Valve VDF conditional tags such as [$WIN32] or [!$LINUX].
		if c == '[' {
			end := i + 1
			for end < n && src[end] != ']' && src[end] != '\n' && src[end] != '\r' {
				end++
			}
			if end < n && src[end] == ']' {
				i = end + 1
				continue
			}
		}
		if c == '{' {
			l.pos = i + 1
			return vdfToken{kind: tokLBrace, start: i, end: i + 1, value: "{"}, true, nil
		}
		if c == '}' {
			l.pos = i + 1
			return vdfToken{kind: tokRBrace, start: i, end: i + 1, value: "}"}, true, nil
		}
		if c == '"' {
			start := i
			i++
			contentStart := i
			// Fast path: scan unescaped string with zero allocations.
			for i < n && src[i] != '"' && src[i] != '\\' {
				i++
			}
			if i < n && src[i] == '"' {
				val := src[contentStart:i]
				i++
				l.pos = i
				return vdfToken{kind: tokString, start: start, end: i, value: val}, true, nil
			}

			var buf strings.Builder
			if i > contentStart {
				buf.WriteString(src[contentStart:i])
			}
			closed := false
			for i < n {
				ch := src[i]
				if ch == '\\' && i+1 < n {
					next := src[i+1]
					switch next {
					case '"':
						buf.WriteByte('"')
					case '\\':
						buf.WriteByte('\\')
					case 'n':
						buf.WriteByte('\n')
					case 'r':
						buf.WriteByte('\r')
					case 't':
						buf.WriteByte('\t')
					default:
						buf.WriteByte('\\')
						buf.WriteByte(next)
					}
					i += 2
					continue
				}
				if ch == '"' {
					i++
					closed = true
					break
				}
				buf.WriteByte(ch)
				i++
			}
			if !closed {
				l.pos = i
				return vdfToken{}, false, fmt.Errorf("unterminated quoted string in localconfig.vdf at offset %d", start)
			}
			l.pos = i
			return vdfToken{kind: tokString, start: start, end: i, value: buf.String()}, true, nil
		}

		// Bare unquoted token.
		start := i
		for i < n && src[i] != ' ' && src[i] != '\t' && src[i] != '\r' && src[i] != '\n' &&
			src[i] != '{' && src[i] != '}' && src[i] != '"' {
			i++
		}
		l.pos = i
		return vdfToken{kind: tokString, start: start, end: i, value: src[start:i]}, true, nil
	}

	l.pos = i
	return vdfToken{}, false, nil
}

func quoteVDFString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := range len(s) {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}
