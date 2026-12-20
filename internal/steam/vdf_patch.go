package steam

import (
	"errors"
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

func walkVDFBlocks(
	src string,
	onBlockClose func(stack []vdfBlock, closed vdfBlock),
	onKV func(stack []vdfBlock, keyTok, valTok vdfToken),
) error {
	lex := newVDFLexer(src)
	var stack []vdfBlock

	for {
		tok, ok, err := lex.next()
		if err != nil {
			return err
		}
		if !ok {
			break
		}

		switch tok.kind {
		case tokLBrace:
			return errors.New("unexpected opening brace in localconfig.vdf")

		case tokRBrace:
			if len(stack) == 0 {
				return errors.New("unexpected closing brace in localconfig.vdf")
			}
			top := stack[len(stack)-1]
			top.rbraceOff = tok.start
			if onBlockClose != nil {
				onBlockClose(stack, top)
			}
			stack = stack[:len(stack)-1]

		case tokString:
			nextTok, hasNext, err := lex.peek()
			if err != nil {
				return err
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
				if onKV != nil {
					onKV(stack, tok, nextTok)
				}
				continue
			}

			return errors.New("unexpected token after key in localconfig.vdf")
		}
	}

	if len(stack) != 0 {
		return errors.New("unclosed block in localconfig.vdf")
	}
	return nil
}

func locateAppLaunchOptions(src, appID string) (launchOptLocation, error) {
	var loc launchOptLocation
	err := walkVDFBlocks(src,
		func(stack []vdfBlock, closed vdfBlock) {
			if isAppsPath(stack) {
				loc.foundAppsBlock = true
				loc.appsBlock = closed
			} else if isTargetAppPath(stack, appID) {
				loc.foundAppBlock = true
				loc.appBlock = closed
			}
		},
		func(stack []vdfBlock, keyTok, valTok vdfToken) {
			if isTargetAppPath(stack, appID) && strings.EqualFold(keyTok.value, "LaunchOptions") {
				loc.foundLaunchOpt = true
				loc.launchOptValStart = valTok.start
				loc.launchOptValEnd = valTok.end
				loc.launchOptValue = valTok.value
			}
		},
	)
	if err != nil {
		return launchOptLocation{}, err
	}
	return loc, nil
}

// readAllLaunchOptionsContent collects Software/Valve/Steam/apps/<appID>/LaunchOptions
// for all apps in a single streaming pass over localconfig.vdf content.
func readAllLaunchOptionsContent(src string) (map[string]string, error) {
	var out map[string]string
	err := walkVDFBlocks(src, nil, func(stack []vdfBlock, keyTok, valTok vdfToken) {
		if len(stack) == 6 && isAppsPath(stack[:5]) && strings.EqualFold(keyTok.value, "LaunchOptions") {
			if out == nil {
				out = make(map[string]string)
			}
			out[stack[5].key] = valTok.value
		}
	})
	if err != nil {
		return nil, err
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
