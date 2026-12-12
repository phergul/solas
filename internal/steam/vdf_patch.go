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
	tokens, err := tokenizeVDF(src)
	if err != nil {
		return launchOptLocation{}, err
	}

	var (
		stack []vdfBlock
		loc   launchOptLocation
	)

	for i := 0; i < len(tokens); {
		tok := tokens[i]
		switch tok.kind {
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
			i++

		case tokString:
			if i+1 < len(tokens) && tokens[i+1].kind == tokLBrace {
				if len(stack) > 0 && stack[len(stack)-1].firstChild < 0 {
					stack[len(stack)-1].firstChild = tok.start
				}
				stack = append(stack, vdfBlock{
					key:        tok.value,
					lbraceOff:  tokens[i+1].start,
					rbraceOff:  -1,
					firstChild: -1,
				})
				i += 2
				continue
			}

			if i+1 < len(tokens) && tokens[i+1].kind == tokString {
				if len(stack) > 0 && stack[len(stack)-1].firstChild < 0 {
					stack[len(stack)-1].firstChild = tok.start
				}
				if isTargetAppPath(stack, appID) && strings.EqualFold(tok.value, "LaunchOptions") {
					valTok := tokens[i+1]
					loc.foundLaunchOpt = true
					loc.launchOptValStart = valTok.start
					loc.launchOptValEnd = valTok.end
					loc.launchOptValue = valTok.value
				}
				i += 2
				continue
			}

			i++

		default:
			i++
		}
	}

	return loc, nil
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

func tokenizeVDF(src string) ([]vdfToken, error) {
	var tokens []vdfToken
	n := len(src)
	for i := 0; i < n; {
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
		if c == '{' {
			tokens = append(tokens, vdfToken{kind: tokLBrace, start: i, end: i + 1, value: "{"})
			i++
			continue
		}
		if c == '}' {
			tokens = append(tokens, vdfToken{kind: tokRBrace, start: i, end: i + 1, value: "}"})
			i++
			continue
		}
		if c == '"' {
			start := i
			i++
			var buf strings.Builder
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
				return nil, fmt.Errorf("unterminated quoted string in localconfig.vdf at offset %d", start)
			}
			tokens = append(tokens, vdfToken{kind: tokString, start: start, end: i, value: buf.String()})
			continue
		}

		// Bare unquoted token.
		start := i
		for i < n && src[i] != ' ' && src[i] != '\t' && src[i] != '\r' && src[i] != '\n' &&
			src[i] != '{' && src[i] != '}' && src[i] != '"' {
			i++
		}
		tokens = append(tokens, vdfToken{kind: tokString, start: start, end: i, value: src[start:i]})
	}
	return tokens, nil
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
	// Handle inline empty or single-line block like `"1091500" {}`.
	if closeLine <= block.lbraceOff {
		openIndent := leadingIndent(src, lineStartOf(src, block.lbraceOff))
		return src[:block.lbraceOff+1] + nl + insertion + openIndent + src[block.rbraceOff:]
	}
	return src[:closeLine] + insertion + src[closeLine:]
}
