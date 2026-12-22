// Package diagnostics owns Cage's local, bounded diagnostic record. Never pass
// terminal traffic, user files, request bodies or credential objects to it.
package diagnostics

import (
	"regexp"
	"strings"
)

const ipv4Address = `(?:[0-9]{1,3}\.){3}[0-9]{1,3}`

// Require either eight groups, an embedded IPv4 tail, or "::". Matching any
// colon-separated hex would also erase timestamps and their diagnostic value.
const ipv6Address = `(?:(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}|(?:[0-9a-f]{1,4}:){6}` + ipv4Address + `|(?:[0-9a-f]{1,4}:){0,6}[0-9a-f]{0,4}::[0-9a-f:.]*)`

const (
	// A truncated quoted value is private through the end of its line.
	// Escaped quotes inside JSON do not terminate the value.
	sensitiveValue = `(?:"(?:\\[^\r\n]|[^"\\\r\n])*"?|'(?:\\[^\r\n]|[^'\\\r\n])*'?|` +
		`“[^”\r\n]*”?|‘[^’\r\n]*’?|「[^」\r\n]*」?|『[^』\r\n]*』?|＂[^＂\r\n]*＂?|＇[^＇\r\n]*＇?|` +
		`[^\s,;}，。；！？、（）【】《》“”‘’「」『』＂＇"']+)`

	// Match quoted paths before treating a space after a filename extension
	// as the beginning of explanatory text. Keep the enclosing quotes.
	pathRoot = `(?:file://|[a-z]:[\\/]|\\\\|\\Users\\|/(?:Users|home|Volumes|mnt|media|private|tmp|var|opt|Applications|usr|etc|run)/|~/)`
	// An apostrophe inside a double-quoted path belongs to the filename.
	quotedPath       = `(?i)(["“「『＂])` + pathRoot + `[^"\r\n”」』＂]+`
	singleQuotedPath = `(?i)(['‘＇])` + pathRoot + `[^'\r\n’＇]+`
	pathChar         = `[^\r\n"'<>:` + "`" + `\s，。；！？、（）【】《》“”‘’「」『』＂＇\\/]`
	// Allow spaces in a bare filename up to the extension or message delimiter.
	pathStem       = `[^.\r\n"'<>:` + "`" + `\s，。；！？、（）【】《》“”‘’「」『』＂＇\\/]+`
	pathSpacedStem = `(?:` + pathStem + ` +)+` + pathStem
	// In these complete messages the verb and status delimit unquoted
	// home paths. Do not cross field separators or consume other lines.
	homeRoot = `(?:[A-Za-z]:[\\/]+(?i:Users)[\\/]+|/(?:Users|home)/)`
	homeWord = `[^.\s"'<>:;=,，。；！？、（）【】《》“”‘’「」『』＂＇\\/]+`
	homeOpen = `(?m)^open ` + homeRoot + `(?:` + homeWord + `(?: +` + homeWord + `)*[\\/]+)+` +
		homeWord + `(?: +` + homeWord + `)+( failed\r?)$`
	// Prefer a known status before matching an optional second name.
	// A longer unstructured description is left to the normal path rules.
	homeProfile = `(?m)^profile dir ` + homeRoot + homeWord + `(?: +` + homeWord + `)??` +
		`((?: (?:failed|permission denied|access denied|not found|失败|权限不足|拒绝访问|未找到))?\r?)$`
	// For extensionless names, only continue past a space with a definite
	// delimiter. Preserve unbounded status text such as "workspace failed".
	pathDelimited    = `(?i)` + pathRoot + `(?:` + pathDirWord + `(?: +` + pathDirWord + `)*[\\/]+)+` + pathSpacedStem + `([，。；！？、])`
	pathFinalBracket = `(?:（[^\r\n"'<>:` + "`" + `\s，。；！？、（）“”‘’\\/]+）|【[^\r\n"'<>:` + "`" + `\s，。；！？、【】“”‘’\\/]+】|《[^\r\n"'<>:` + "`" + `\s，。；！？、《》“”‘’\\/]+》)`
	pathDirBracket   = `(?:（[^\r\n"'<>:` + "`" + `，。；！？、（）“”‘’\\/]+）|【[^\r\n"'<>:` + "`" + `，。；！？、【】“”‘’\\/]+】|《[^\r\n"'<>:` + "`" + `，。；！？、《》“”‘’\\/]+》)`
	pathFinalSeg     = `(?:` + pathSpacedStem + `\.)?(?:` + pathChar + `|` + pathFinalBracket + `)+`
	pathDirWord      = `(?:` + pathChar + `|` + pathDirBracket + `)+`
	winPathBody      = `(?:(?:` + pathDirWord + `(?:[ ]+` + pathDirWord + `)*[\\/]+)+(?:` + pathFinalSeg + `)?|` + pathFinalSeg + `)`
	unixPathBody     = `(?:(?:` + pathDirWord + `(?:[ ]+` + pathDirWord + `)*/)+(?:` + pathFinalSeg + `)?|` + pathFinalSeg + `)`
)

var patterns = []struct {
	re          *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`), ""},
	{regexp.MustCompile(`(?i)(\b(?:cookie|set-cookie|authorization|proxy-authorization)["']?[ \t]*[:=][ \t]*).*`), "${1}[redacted]"},
	{regexp.MustCompile(`(?is)-----BEGIN [^-]*(?:PRIVATE KEY|CERTIFICATE)-----.*?(?:-----END [^-]+-----|$)`), "[redacted key]"},
	{regexp.MustCompile(quotedPath), "${1}[home path]"},
	{regexp.MustCompile(singleQuotedPath), "${1}[home path]"},
	{regexp.MustCompile(homeOpen), "open [home path]${1}"},
	{regexp.MustCompile(homeProfile), "profile dir [home path]${1}"},
	{regexp.MustCompile(pathDelimited), "[home path]${1}"},
	// The generic URL pattern would stop partway through a spaced file URI.
	{regexp.MustCompile(`(?i)file://+(?:[a-z]:/)?` + unixPathBody), "[url]"},
	{regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s<>"'` + "`" + `]+`), "[url]"},
	// A proxy address can be logged without its scheme. Redact the entire
	// authority before the email or host patterns can leave the password.
	{regexp.MustCompile(`(?i)(^|[\s"'=(,;])[^:\s/@="'<>]+:[^@\s"'<>]+@(?:\[[a-z0-9:.%_-]+\]|[a-z0-9._-]+)(?::[0-9]+)?`), "${1}[endpoint]"},
	{regexp.MustCompile(`\b[0-9a-fA-F]{8}(?:[- \t]+[0-9a-fA-F]{8}){7}\b`), "[redacted recovery key]"},
	{regexp.MustCompile(`(?i)\b(?:Bearer|Basic)\s+[a-z0-9._~+/=-]+`), "[redacted authorization]"},
	{regexp.MustCompile(`(?i)([?&](?:code|state|session|ticket|token|access[_-]?token|refresh[_-]?token|id[_-]?token|api[_-]?key|apikey|key|secret|password|sig|signature|auth)=)[^&\s"'<>]+`), "${1}[redacted]"},
	{regexp.MustCompile(`(?i)(["'“‘「『＂＇]?(?:password|passwd|pwd|pass[_-]?phrase|private[_-]?key|preshared[_-]?key|psk|token|access[_-]?token|refresh[_-]?token|id[_-]?token|api[_-]?key|apikey|secret|client[_-]?secret|authorization|proxy-authorization|cookie|set-cookie|auth|credential|subscription[_-]?url)["'”’」』＂＇]?\s*[:=：]\s*)` + sensitiveValue), "${1}[redacted]"},
	{regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{8,}|gh[pousr]_[A-Za-z0-9_]{12,}|github_pat_[A-Za-z0-9_]+|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]+|AIza[0-9A-Za-z_-]{20,}|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)\b`), "[redacted token]"},
	// Imported proxy names are replaced with 24-character node IDs at runtime.
	{regexp.MustCompile(`\b(?:[a-fA-F0-9]{24,}|[a-fA-F0-9]{8}(?:-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12})\b`), "[redacted id]"},
	// Lima formats socket paths with Go's %#q, usually as backtick strings.
	{regexp.MustCompile("(?i)`(?:[a-z]:[\\\\/]|/|\\\\\\\\)[^`\\r\\n]+`"), "`[home path]`"},
	{regexp.MustCompile(`(?i)(?:\\\\\?\\)?[a-z]:[\\/]+` + winPathBody), "[home path]"},
	// UNC prefixes and separators may be doubled in JSON diagnostics.
	{regexp.MustCompile(`(?i)\\{2,4}(?:\?\\{1,2}UNC\\{1,2})?[a-z0-9._-]+\\{1,2}` + winPathBody), "[home path]"},
	{regexp.MustCompile(`(?i)(^|[\s"'(=：，。（【《“‘])~/` + unixPathBody), "${1}[home path]"},
	{regexp.MustCompile(`(?i)(^|[\s"'(=：，。（【《“‘])\\Users\\` + winPathBody), "${1}[home path]"},
	{regexp.MustCompile(`(?i)/(?:Users|home|Volumes|mnt|media|private|tmp|var|opt|Applications|usr|etc|run)/` + unixPathBody), "[home path]"},
	{regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`), "[email]"},
	// IPv6 must precede IPv4 so mapped addresses are removed as a whole. These
	// expressions also run in GuestRunner's Python re engine.
	{regexp.MustCompile(`(?i)(^|[^a-z0-9_])(?:\[` + ipv6Address + `(?:%[a-z0-9_.-]+)?\](?::[0-9]+)?|` + ipv6Address + `(?:%[a-z0-9_.-]+)?)`), "${1}[ip]"},
	{regexp.MustCompile(`\b` + ipv4Address + `\b(?::[0-9]+)?`), "[ip]"},
	// Older logs already contain masked IPs with their original ports attached.
	{regexp.MustCompile(`\[ip\]:[0-9]+`), "[ip]"},
}

// Core errors contain bare endpoints as well as URLs. Match the whole endpoint,
// including its port, before considering a dotted word in a diagnostic message.
const bareHost = `(?i:(?:[a-z0-9_][a-z0-9_-]*\.)+(?:xn--[a-z0-9-]+|[a-z]{2,}(?:-[a-z0-9-]+)?)\b\.?(?::[0-9]+)?)`
const operationLead = `(?:call |then |recovery=)`
const localeLead = `(?:Locale=|LANG=|LC_ALL=|locale \()`
const cageFile = `(?:lima\.yaml|setup\.sh|main\.go)`
const fileLead = `(?:writing|reading|opening) (?:` + cageFile + ` and )*`
const sourceLead = `panic at `

// usererror.Coded closes a message with （代码 <code>）. Dial-failure codes are
// dotted, so bareHost would mask them. The marker does not start on a word
// boundary, unlike the leads above, so it has to be its own alternative.
// The same dotted words outside a diagnostic context are still hosts.
const diagnosticLead = `（代码 `

// The 18 codes in docs/guide/network.md, “节点连不上时提示里的代码”.
// Any other reason, an extra label, or a port remains a host.
const diagnosticCode = `node\.(?:` +
	`bind\.(?:interface-missing|address-unavailable|refused)|` +
	`resolve\.(?:not-found|unavailable)|` +
	`connect\.(?:refused|timeout|unreachable|reset)|` +
	`handshake\.(?:reality|ech|certificate|not-tls|rejected|timeout|closed|tls)|` +
	`forward\.closed)`

// Match only a complete JSON code field. The same value in a host field,
// or with an extra label, port or path, still goes through bareHost.
const jsonDiagnostic = `[{,][ \t]*"code"[ \t]*:[ \t]*"` + diagnosticCode + `"[ \t]*[,}]`

var hostInMessage = regexp.MustCompile(jsonDiagnostic + `|` +
	`(\b(?:` + operationLead + `|` + localeLead + `|` + fileLead + `|` + sourceLead + `)|` + diagnosticLead + `|\b)(` + bareHost + `)`)

// A filename such as setup.sh can also be an endpoint. Preserve only complete,
// known diagnostic forms. A port or a further domain label still masks the host.
var publicDiagnostic = regexp.MustCompile(`^(?:` +
	jsonDiagnostic + `|` +
	operationLead + `(?:network\.check|settings\.probe|proxy\.(?:route|select))|` +
	localeLead + `(?:C|[a-zA-Z]{2,3}_[a-zA-Z]{2,3})\.UTF-8|` +
	fileLead + cageFile + `|` +
	sourceLead + `main\.go:[0-9]+|` +
	diagnosticLead + diagnosticCode + `)$`)

func Redact(s string) string {
	return RedactWithPublicNames(s, nil)
}

// RedactWithPublicNames keeps exact public protocol names in Agent feedback.
// A URL, a host with a port or an additional domain label is still private.
func RedactWithPublicNames(s string, names map[string]bool) string {
	for _, p := range patterns {
		s = p.re.ReplaceAllString(s, p.replacement)
	}
	s = hostInMessage.ReplaceAllStringFunc(s, func(match string) string {
		if publicDiagnostic.MatchString(match) {
			return match
		}
		parts := hostInMessage.FindStringSubmatch(match)
		if names[strings.TrimSuffix(parts[2], ".")] {
			return match
		}
		return parts[1] + "[host]"
	})
	return strings.ToValidUTF8(s, "�")
}
