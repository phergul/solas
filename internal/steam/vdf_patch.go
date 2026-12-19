package steam

import (
	"errors"
	"fmt"
	"strings"
)

// PatchLocalConfigContent surgically updates or inserts LaunchOptions for appID in localconfig.vdf content.
// It never round-trips through a map: all untouched bytes, comments, whitespace, and key ordering are preserved verbatim.
func PatchLocalConfigContent(content, appID, solasBin string) (patched string, changed bool, prevOpts string, newOpts string, err error) {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return "", false, "", "", errors.New("app ID must not be empty")
	}

	loc, err := locateAppLaunchOptions(content, appID)
	if err != nil {
		return "", false, "", "", err
	}

	if loc.foundLaunchOpt {
		prevOpts = loc.launchOptValue
		newOpts = HookLaunchOptions(prevOpts, solasBin)
		if newOpts == prevOpts {
			return content, false, prevOpts, newOpts, nil
		}
		patched = content[:loc.launchOptValStart] + quoteVDFString(newOpts) + content[loc.launchOptValEnd:]
		return patched, true, prevOpts, newOpts, nil
	}

	newOpts = HookLaunchOptions("", solasBin)
	nl := detectNewline(content)

	if loc.foundAppBlock {
		patched = insertIntoBlock(
			content,
			loc.appBlock,
			`"LaunchOptions"`+"\t\t"+quoteVDFString(newOpts),
			nl,
		)
		return patched, true, "", newOpts, nil
	}

	if !loc.foundAppsBlock {
		return "", false, "", "", errors.New("localconfig.vdf missing Software/Valve/Steam/apps section")
	}

	appIndent := childIndentForBlock(content, loc.appsBlock)
	propIndent := appIndent + "\t"
	blockLines := appIndent + quoteVDFString(appID) + nl +
		appIndent + "{" + nl +
		propIndent + `"LaunchOptions"` + "\t\t" + quoteVDFString(newOpts) + nl +
		appIndent + "}" + nl

	patched = insertRawBeforeBlockClose(content, loc.appsBlock, blockLines, nl)
	return patched, true, "", newOpts, nil
}

// UnpatchLocalConfigContent surgically removes a Solas hook from appID's LaunchOptions in localconfig.vdf,
// restoring restoreOptions (or clearing LaunchOptions to "" when restoreOptions is empty or itself a Solas hook).
// If LaunchOptions is absent or not hooked by Solas, it is a no-op (changed=false).
func UnpatchLocalConfigContent(content, appID, restoreOptions string) (patched string, changed bool, prevOpts string, newOpts string, err error) {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return "", false, "", "", errors.New("app ID must not be empty")
	}

	loc, err := locateAppLaunchOptions(content, appID)
	if err != nil {
		return "", false, "", "", err
	}
	if !loc.foundLaunchOpt {
		return content, false, "", "", nil
	}

	prevOpts = loc.launchOptValue
	if !IsHooked(prevOpts) {
		return content, false, prevOpts, prevOpts, nil
	}

	newOpts = strings.TrimSpace(restoreOptions)
	if IsHooked(newOpts) {
		newOpts = ""
	}

	patched = content[:loc.launchOptValStart] + quoteVDFString(newOpts) + content[loc.launchOptValEnd:]
	return patched, true, prevOpts, newOpts, nil
}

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

type vdfBlock struct {
	key        string
	lbraceOff  int
	rbraceOff  int
	firstChild int
}

type launchOptLocation struct {
	foundAppsBlock    bool
	appsBlock         vdfBlock
	foundAppBlock     bool
	appBlock          vdfBlock
	foundLaunchOpt    bool
	launchOptValStart int
	launchOptValEnd   int
	launchOptValue    string
}

func locateAppLaunchOptions(src, appID string) (launchOptLocation, error) {
	lex := newVDFLexer(src)

	var (
		stack []vdfBlock
		loc   launchOptLocation
	)

	for {
		tok, ok, err := lex.next()
		if err != nil {
			return launchOptLocation{}, err
		}
		if !ok {
			break
		}

		switch tok.kind {
		case tokLBrace:
			return launchOptLocation{}, errors.New("unexpected opening brace in localconfig.vdf")

		case tokRBrace:
			if len(stack) == 0 {
				return launchOptLocation{}, errors.New("unexpected closing brace in localconfig.vdf")
			}
			top := stack[len(stack)-1]
			top.rbraceOff = tok.start

			if isAppsPath(stack) {
				loc.foundAppsBlock = true
				loc.appsBlock = top
			} else if isTargetAppPath(stack, appID) {
				loc.foundAppBlock = true
				loc.appBlock = top
			}

			stack = stack[:len(stack)-1]

		case tokString:
			nextTok, hasNext, err := lex.peek()
			if err != nil {
				return launchOptLocation{}, err
			}
			if hasNext && nextTok.kind == tokLBrace {
				_, _, _ = lex.next()
				if len(stack) > 0 && stack[len(stack)-1].firstChild < 0 {
					stack[len(stack)-1].firstChild = tok.start
				}
				stack = append(stack, vdfBlock{
					key:        tok.value,
					lbraceOff:  nextTok.start,
					rbraceOff:  -1,
					firstChild: -1,
				})
				continue
			}

			if hasNext && nextTok.kind == tokString {
				_, _, _ = lex.next()
				if len(stack) > 0 && stack[len(stack)-1].firstChild < 0 {
					stack[len(stack)-1].firstChild = tok.start
				}
				if isTargetAppPath(stack, appID) && strings.EqualFold(tok.value, "LaunchOptions") {
					loc.foundLaunchOpt = true
					loc.launchOptValStart = nextTok.start
					loc.launchOptValEnd = nextTok.end
					loc.launchOptValue = nextTok.value
				}
				continue
			}

			return launchOptLocation{}, errors.New("unexpected token after key in localconfig.vdf")
		}
	}

	if len(stack) != 0 {
		return launchOptLocation{}, errors.New("unclosed block in localconfig.vdf")
	}

	return loc, nil
}

// readAllLaunchOptionsContent collects Software/Valve/Steam/apps/<appID>/LaunchOptions
// for all apps in a single streaming pass over localconfig.vdf content.
func readAllLaunchOptionsContent(src string) (map[string]string, error) {
	lex := newVDFLexer(src)

	var (
		stack []string
		out   map[string]string
	)

	for {
		tok, ok, err := lex.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}

		switch tok.kind {
		case tokLBrace:
			return nil, errors.New("unexpected opening brace in localconfig.vdf")

		case tokRBrace:
			if len(stack) == 0 {
				return nil, errors.New("unexpected closing brace in localconfig.vdf")
			}
			stack = stack[:len(stack)-1]

		case tokString:
			nextTok, hasNext, err := lex.peek()
			if err != nil {
				return nil, err
			}
			if hasNext && nextTok.kind == tokLBrace {
				_, _, _ = lex.next()
				stack = append(stack, tok.value)
				continue
			}
			if hasNext && nextTok.kind == tokString {
				_, _, _ = lex.next()
				if isAnyAppKeyPath(stack) && strings.EqualFold(tok.value, "LaunchOptions") {
					if out == nil {
						out = make(map[string]string)
					}
					out[stack[5]] = nextTok.value
				}
				continue
			}

			return nil, errors.New("unexpected token after key in localconfig.vdf")
		}
	}

	if len(stack) != 0 {
		return nil, errors.New("unclosed block in localconfig.vdf")
	}

	return out, nil
}

func isAppsPath(stack []vdfBlock) bool {
	if len(stack) != 5 {
		return false
	}
	return strings.EqualFold(stack[0].key, "UserLocalConfigStore") &&
		strings.EqualFold(stack[1].key, "Software") &&
		strings.EqualFold(stack[2].key, "Valve") &&
		strings.EqualFold(stack[3].key, "Steam") &&
		strings.EqualFold(stack[4].key, "apps")
}

func isTargetAppPath(stack []vdfBlock, appID string) bool {
	return len(stack) == 6 && isAppsPath(stack[:5]) && stack[5].key == appID
}

func isAnyAppKeyPath(stack []string) bool {
	if len(stack) != 6 {
		return false
	}
	return strings.EqualFold(stack[0], "UserLocalConfigStore") &&
		strings.EqualFold(stack[1], "Software") &&
		strings.EqualFold(stack[2], "Valve") &&
		strings.EqualFold(stack[3], "Steam") &&
		strings.EqualFold(stack[4], "apps")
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

func detectNewline(src string) string {
	if strings.Contains(src, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

func lineStartOf(src string, offset int) int {
	offset = min(offset, len(src))
	idx := strings.LastIndexByte(src[:offset], '\n')
	if idx < 0 {
		return 0
	}
	return idx + 1
}

func leadingIndent(src string, lineStart int) string {
	i := lineStart
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	return src[lineStart:i]
}

func childIndentForBlock(src string, block vdfBlock) string {
	if block.firstChild >= 0 {
		ls := lineStartOf(src, block.firstChild)
		if ls > block.lbraceOff {
			return leadingIndent(src, ls)
		}
	}
	closeLine := lineStartOf(src, block.rbraceOff)
	return leadingIndent(src, closeLine) + "\t"
}

func insertIntoBlock(src string, block vdfBlock, lineBody, nl string) string {
	indent := childIndentForBlock(src, block)
	return insertRawBeforeBlockClose(src, block, indent+lineBody+nl, nl)
}

func insertRawBeforeBlockClose(src string, block vdfBlock, insertion, nl string) string {
	closeLine := lineStartOf(src, block.rbraceOff)
	// Handle inline empty or single-line block like `"1091500" {}` or `"1091500" { "LastPlayed" "1" }`.
	if closeLine <= block.lbraceOff {
		openIndent := leadingIndent(src, lineStartOf(src, block.lbraceOff))
		inner := strings.TrimSpace(src[block.lbraceOff+1 : block.rbraceOff])
		if inner != "" {
			childIndent := openIndent + "\t"
			return src[:block.lbraceOff+1] + nl + childIndent + inner + nl + insertion + openIndent + src[block.rbraceOff:]
		}
		return src[:block.lbraceOff+1] + nl + insertion + openIndent + src[block.rbraceOff:]
	}
	return src[:closeLine] + insertion + src[closeLine:]
}
