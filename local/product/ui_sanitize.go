package main

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const uiRedactedTag = "[已脱敏]"

const (
	// A truncated quoted value is private through the end of its line.
	// Escaped quotes inside JSON do not terminate the value.
	uiSensitiveValue = `(?:"(?:\\[^\r\n]|[^"\\\r\n])*"?|'(?:\\[^\r\n]|[^'\\\r\n])*'?|` +
		`“[^”\r\n]*”?|‘[^’\r\n]*’?|「[^」\r\n]*」?|『[^』\r\n]*』?|＂[^＂\r\n]*＂?|＇[^＇\r\n]*＇?|` +
		`[^\s,;}，。；！？、（）【】《》“”‘’「」『』＂＇"']+)`

	// Match quoted paths before treating a space after a filename extension
	// as the beginning of explanatory text. Keep the enclosing quotes.
	uiPathRoot = `(?:file://|[a-z]:[\\/]|\\\\|\\Users\\|/(?:Users|home)/)`
	// An apostrophe inside a double-quoted path belongs to the filename.
	uiQuotedPath       = `(?i)(["“「『＂])` + uiPathRoot + `[^"\r\n”」』＂]+`
	uiSingleQuotedPath = `(?i)(['‘＇])` + uiPathRoot + `[^'\r\n’＇]+`
	uiPathChar         = `[^\r\n"'<>:` + "`" + `\s，。；！？、（）【】《》“”‘’「」『』＂＇\\/]`
	// Allow spaces in a bare filename up to the extension or message delimiter.
	uiPathStem       = `[^.\r\n"'<>:` + "`" + `\s，。；！？、（）【】《》“”‘’「」『』＂＇\\/]+`
	uiPathSpacedStem = `(?:` + uiPathStem + ` +)+` + uiPathStem
	// In these complete messages the verb and status delimit unquoted
	// home paths. Do not cross field separators or consume other lines.
	uiHomeRoot = `(?:[A-Za-z]:[\\/]+(?i:Users)[\\/]+|/(?:Users|home)/)`
	uiHomeWord = `[^.\s"'<>:;=,，。；！？、（）【】《》“”‘’「」『』＂＇\\/]+`
	uiHomeOpen = `(?m)^open ` + uiHomeRoot + `(?:` + uiHomeWord + `(?: +` + uiHomeWord + `)*[\\/]+)+` +
		uiHomeWord + `(?: +` + uiHomeWord + `)+( failed\r?)$`
	// Prefer a known status before matching an optional second name.
	// A longer unstructured description is left to the normal path rules.
	uiHomeProfile = `(?m)^profile dir ` + uiHomeRoot + uiHomeWord + `(?: +` + uiHomeWord + `)??` +
		`((?: (?:failed|permission denied|access denied|not found|失败|权限不足|拒绝访问|未找到))?\r?)$`
	// For extensionless names, only continue past a space with a definite
	// delimiter. Preserve unbounded status text such as "workspace failed".
	uiPathDelimited    = `(?i)` + uiPathRoot + `(?:` + uiPathDirWord + `(?: +` + uiPathDirWord + `)*[\\/]+)+` + uiPathSpacedStem + `([，。；！？、])`
	uiPathFinalBracket = `(?:（[^\r\n"'<>:` + "`" + `\s，。；！？、（）“”‘’\\/]+）|【[^\r\n"'<>:` + "`" + `\s，。；！？、【】“”‘’\\/]+】|《[^\r\n"'<>:` + "`" + `\s，。；！？、《》“”‘’\\/]+》)`
	uiPathDirBracket   = `(?:（[^\r\n"'<>:` + "`" + `，。；！？、（）“”‘’\\/]+）|【[^\r\n"'<>:` + "`" + `，。；！？、【】“”‘’\\/]+】|《[^\r\n"'<>:` + "`" + `，。；！？、《》“”‘’\\/]+》)`
	uiPathFinalSeg     = `(?:` + uiPathSpacedStem + `\.)?(?:` + uiPathChar + `|` + uiPathFinalBracket + `)+`
	uiPathDirWord      = `(?:` + uiPathChar + `|` + uiPathDirBracket + `)+`
	uiWinPathBody      = `(?:(?:` + uiPathDirWord + `(?:[ ]+` + uiPathDirWord + `)*[\\/]+)+(?:` + uiPathFinalSeg + `)?|` + uiPathFinalSeg + `)`
	uiUnixPathBody     = `(?:(?:` + uiPathDirWord + `(?:[ ]+` + uiPathDirWord + `)*/)+(?:` + uiPathFinalSeg + `)?|` + uiPathFinalSeg + `)`
)

var (
	uiQuotedFilename       = regexp.MustCompile(uiQuotedPath)
	uiSingleQuotedFilename = regexp.MustCompile(uiSingleQuotedPath)
	uiOpenFailure          = regexp.MustCompile(uiHomeOpen)
	uiProfileDir           = regexp.MustCompile(uiHomeProfile)
	uiDelimitedFilename    = regexp.MustCompile(uiPathDelimited)
)

var uiFallbackRedactions = []*regexp.Regexp{
	// Credentials and synthetic/real tokens (including Chinese-punctuated, Chinese-quoted & JSON-quoted errors).
	regexp.MustCompile(`(?i)\b(?:Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+`),
	regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{8,}|gh[pousr]_[A-Za-z0-9_]{12,}|github_pat_[A-Za-z0-9_]+|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]+|AIza[0-9A-Za-z_-]{20,}|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)\b`),
	regexp.MustCompile(`(?i)["'“‘「『＂＇]?(?:password|passwd|pwd|pass[_-]?phrase|private[_-]?key|preshared[_-]?key|psk|access[_-]?token|refresh[_-]?token|api[_-]?key|apikey|token|secret)["'”’」』＂＇]?\s*[:=：]\s*` + uiSensitiveValue),
	// Sensitive file URI, extended/UNC Windows paths, drive paths, and Unix home paths.
	regexp.MustCompile(`(?i)file://+(?:[a-z]:/)?` + uiUnixPathBody),
	regexp.MustCompile(`(?i)(?:\\\\\?\\)?[A-Za-z]:[\\/]+Users[\\/]+` + uiWinPathBody),
	// UNC prefixes and separators may be doubled in JSON diagnostics.
	regexp.MustCompile(`(?i)\\{2,4}(?:\?\\{1,2}UNC\\{1,2})?[a-z0-9._-]+\\{1,2}` + uiWinPathBody),
	regexp.MustCompile(`(?i)(?:^|[\s"'(=：，。（【《“‘])\\Users\\` + uiWinPathBody),
	regexp.MustCompile(`(?i)(?:^|[\s"'(=：，。（【《“‘])/(?:Users|home)/` + uiUnixPathBody),
}

// uiSanitizeText removes ANSI escape sequences and unsafe control/bidi
// characters from terminal output or error text, and redacts any explicitly
// supplied sensitive strings (such as a home directory path, owner marker, or
// synthetic test secret). It never expands untrusted escape codes.
func uiSanitizeText(s string, secrets ...string) string {
	// Mask before stripping: an escape may consume the start of a path.
	s = uiRedact(s, secrets)
	if uiIsCleanText(s) {
		return s
	}
	// Mask again: removing a control can join two fragments of a path.
	return uiRedact(uiStripControls(s), secrets)
}

func uiReplaceCaseFold(s, target string) string {
	if len(target) < 4 {
		return s
	}
	lowerS := strings.ToLower(s)
	lowerT := strings.ToLower(target)
	if len(lowerS) != len(s) || len(lowerT) != len(target) {
		return strings.ReplaceAll(s, target, uiRedactedTag)
	}
	var b strings.Builder
	pos := 0
	for {
		idx := strings.Index(lowerS[pos:], lowerT)
		if idx < 0 {
			if pos == 0 {
				return s
			}
			b.WriteString(s[pos:])
			return b.String()
		}
		b.WriteString(s[pos : pos+idx])
		b.WriteString(uiRedactedTag)
		pos += idx + len(lowerT)
	}
}

func uiSecretVariants(secret string) []string {
	out := []string{secret}
	add := func(v string) {
		if len(v) < 4 {
			return
		}
		for _, existing := range out {
			if existing == v {
				return
			}
		}
		out = append(out, v)
	}
	if strings.ContainsAny(secret, `\/`) {
		slash := strings.ReplaceAll(secret, `\`, `/`)
		back := strings.ReplaceAll(secret, `/`, `\`)
		add(slash)
		add(back)
		trimmed := strings.TrimRight(slash, `/`)
		add(trimmed)
		add(strings.ReplaceAll(trimmed, `/`, `\`))
		parts := strings.Split(trimmed, "/")
		for i, p := range parts {
			if i == 0 && len(p) == 2 && p[1] == ':' {
				continue
			}
			parts[i] = url.PathEscape(p)
		}
		enc := strings.Join(parts, "/")
		add(enc)
		if strings.HasPrefix(enc, "/") {
			add("file://" + enc)
		} else {
			add("file:///" + enc)
		}
		// If secret is a user profile directory (e.g. C:\Users\First Family),
		// also add the Users/<name> suffix so trailing-slash-free UNC forms
		// like \\HOST\Users\First Family are never partially exposed.
		if len(parts) >= 2 {
			parent := strings.ToLower(parts[len(parts)-2])
			rawParts := strings.Split(trimmed, "/")
			leaf := rawParts[len(rawParts)-1]
			if (parent == "users" || parent == "home") && len(leaf) >= 4 {
				suffix := rawParts[len(rawParts)-2] + "/" + leaf
				add(suffix)
				add(strings.ReplaceAll(suffix, `/`, `\`))
			}
		}
	}
	return out
}

func uiRedact(s string, secrets []string) string {
	// Redact the whole delimited path before replacing a known home prefix.
	s = uiQuotedFilename.ReplaceAllString(s, "${1}"+uiRedactedTag)
	s = uiSingleQuotedFilename.ReplaceAllString(s, "${1}"+uiRedactedTag)
	s = uiOpenFailure.ReplaceAllString(s, "open "+uiRedactedTag+"${1}")
	s = uiProfileDir.ReplaceAllString(s, "profile dir "+uiRedactedTag+"${1}")
	for _, secret := range secrets {
		if len(secret) < 4 {
			continue
		}
		for _, variant := range uiSecretVariants(secret) {
			s = uiReplaceCaseFold(s, variant)
		}
		if !uiIsCleanText(secret) {
			secret = uiStripControls(secret)
			if secret != "" {
				for _, variant := range uiSecretVariants(secret) {
					s = uiReplaceCaseFold(s, variant)
				}
			}
		}
		// Windows diagnostics may change case or use JSON-escaped separators.
		// Only match the supplied drive path. Treat every component literally.
		if len(secret) >= 4 && secret[1] == ':' && (secret[2] == '\\' || secret[2] == '/') && strings.ContainsAny(s, "/\\") {
			parts := strings.Split(strings.ReplaceAll(secret, "\\", "/"), "/")
			for i := range parts {
				parts[i] = regexp.QuoteMeta(parts[i])
			}
			re, err := regexp.Compile("(?i)" + strings.Join(parts, `[\\/]{1,2}`))
			if err != nil {
				return uiRedactedTag
			}
			s = re.ReplaceAllString(s, uiRedactedTag)
		}
	}
	s = uiDelimitedFilename.ReplaceAllString(s, uiRedactedTag+"${1}")
	for _, re := range uiFallbackRedactions {
		s = re.ReplaceAllStringFunc(s, func(m string) string {
			if len(m) > 0 {
				r, size := utf8.DecodeRuneInString(m)
				if unicode.IsSpace(r) || strings.ContainsRune(`"'(=：，。（【《“‘`, r) {
					return m[:size] + uiRedactedTag
				}
			}
			return uiRedactedTag
		})
	}
	return s
}

func uiStripControls(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c == 0x1b {
			i = uiSkipEscape(s, i)
			continue
		}
		if c < 0x80 {
			if c == '\n' || c == '\t' || (c >= 0x20 && c != 0x7f) {
				b.WriteByte(c)
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		if uiAllowedRune(r) {
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

func uiIsCleanText(s string) bool {
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			if c == 0x1b || c == 0x7f || (c < 0x20 && c != '\n' && c != '\t') {
				return false
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && size == 1) || !uiAllowedRune(r) {
			return false
		}
		i += size
	}
	return true
}

func uiAllowedRune(r rune) bool {
	if r == '\n' || r == '\t' {
		return true
	}
	if unicode.IsControl(r) {
		return false
	}
	// Strip Bidi override / format characters that could visually spoof text.
	if unicode.Is(unicode.Cf, r) {
		return false
	}
	return true
}

// uiSkipEscape skips ANSI CSI (\x1b[...), OSC (\x1b]...\x07 or \x1b\\),
// or 2-byte ESC sequences cleanly without panicking on truncated escapes.
func uiSkipEscape(s string, i int) int {
	n := len(s)
	if i+1 >= n {
		return n
	}
	switch s[i+1] {
	case '[': // CSI: ESC [ params final(0x40..0x7E)
		j := i + 2
		for j < n && !(s[j] >= 0x40 && s[j] <= 0x7e) {
			j++
		}
		if j < n {
			return j + 1
		}
		return n
	case ']': // OSC: ESC ] ... (BEL or ESC \)
		j := i + 2
		for j < n {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < n && s[j+1] == '\\' {
				return j + 2
			}
			j++
		}
		return n
	default:
		return i + 2
	}
}

func uiSanitizeError(err error, secrets ...string) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(uiSanitizeText(err.Error(), secrets...))
	if msg == "" {
		return "操作未能完成，请重试或按 20 复查状态。"
	}
	return msg
}
