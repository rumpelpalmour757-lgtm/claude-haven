package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const uiRedactedTag = "[已脱敏]"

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

func uiRedact(s string, secrets []string) string {
	for _, secret := range secrets {
		if len(secret) < 4 {
			continue
		}
		s = strings.ReplaceAll(s, secret, uiRedactedTag)
		if !uiIsCleanText(secret) {
			secret = uiStripControls(secret)
			if secret != "" {
				s = strings.ReplaceAll(s, secret, uiRedactedTag)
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
