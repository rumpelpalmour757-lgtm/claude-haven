package main

import (
	"bytes"
	"strings"
	"sync"
	"time"
)

// uiKitVersion parses KIT_VERSION from the embedded environment_report.py with
// a zero-regex SIMD-accelerated bytes.Index scanner strictly equivalent to
// embeddedKitVersion in kit.go. Eliminates regexp NFA compilation overhead on
// cold CLI startup while preserving the exact trust boundary.
var uiKitVersion = sync.OnceValue(func() string {
	src, err := kitFS.ReadFile("kitref/environment_report.py")
	if err != nil {
		return kitUnknownVersion
	}
	return uiParseKitVersion(src)
})

var uiKitVersionPrefix = []byte("KIT_VERSION")
var uiKitVersionExactPrefix = []byte(`KIT_VERSION = "`)

func uiParseKitVersion(src []byte) string {
	var matched []byte
	found := 0
	pos := 0
	for pos < len(src) {
		idx := bytes.Index(src[pos:], uiKitVersionPrefix)
		if idx < 0 {
			break
		}
		lineStart := pos + idx
		pos = lineStart + len(uiKitVersionPrefix)
		if lineStart > 0 && src[lineStart-1] != '\n' {
			continue
		}
		rest := src[pos:]
		lineEndRel := bytes.IndexByte(rest, '\n')
		var tail []byte
		if lineEndRel < 0 {
			tail = rest
			pos = len(src)
		} else {
			tail = rest[:lineEndRel]
			pos += lineEndRel + 1
		}
		j := 0
		for j < len(tail) && (tail[j] == ' ' || tail[j] == '\t') {
			j++
		}
		if j < len(tail) && tail[j] == '=' {
			found++
			if found > 1 {
				return kitUnknownVersion
			}
			matched = src[lineStart : lineStart+len(uiKitVersionPrefix)+len(tail)]
		}
	}
	if found != 1 {
		return kitUnknownVersion
	}
	if len(matched) > 0 && matched[len(matched)-1] == '\r' {
		matched = matched[:len(matched)-1]
	}
	if !bytes.HasPrefix(matched, uiKitVersionExactPrefix) || matched[len(matched)-1] != '"' {
		return kitUnknownVersion
	}
	ver := matched[len(uiKitVersionExactPrefix) : len(matched)-1]
	if !uiValidSemver3(ver) {
		return kitUnknownVersion
	}
	return string(ver)
}

func uiValidSemver3(b []byte) bool {
	if len(b) < 5 || len(b) > 11 {
		return false
	}
	parts := 0
	digits := 0
	for _, c := range b {
		if c >= '0' && c <= '9' {
			digits++
			if digits > 3 {
				return false
			}
			continue
		}
		if c == '.' {
			if digits == 0 || parts >= 2 {
				return false
			}
			parts++
			digits = 0
			continue
		}
		return false
	}
	return parts == 2 && digits >= 1 && digits <= 3
}

const (
	uiReportHTMLHead = "<!doctype html><html lang=\"zh-CN\"><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; style-src 'unsafe-inline'\"><title>Haven · 检查摘要</title><style>body{font:16px/1.7 system-ui;background:#f0f4f2;color:#17312c;max-width:740px;margin:4vh auto;padding:0 20px}main{background:#fff;border:1px solid #d8e3df;border-radius:18px;padding:6%}small{letter-spacing:.14em;color:#1c6d59;font-weight:700}h1{letter-spacing:-.04em;margin:.4em 0}pre{white-space:pre-wrap;overflow-wrap:anywhere;font:15px/1.8 system-ui;border-top:1px solid #c5d6d1;padding-top:1.5em}footer{color:#49625c;font-size:13px}@media print{body{margin:0}main{border:0;padding:0}}</style><main><small>HAVEN LOCAL  /  " + version + "</small><h1>本机检查摘要</h1><footer>脱敏分享版　·　未包含用户名、网络地址、时区或聊天内容</footer><pre>"
	uiReportHTMLTail = "</pre></main></html>"

	uiReportHeadNote = "\n以下仅列十分钟内且本机观测未发现变化的历史样本，不能证明当前状态。未列出请重测。\n"
	uiReportLiveHdr  = "\n最近一次手动联网抽检（本次会话）\n"
	uiReportKitHdr   = "\n最近一次扩展体检（本次会话）\n"
	uiReportFootNote = "\n仅检查指定样本路径。系统和设备仍然共用，本摘要不验证账户断网。\n未验证 Claude 实际流量、账户状态或平台关联。"

	uiVerdictYes         = "已确认"
	uiVerdictNo          = "未通过或未检查"
	uiVerdictUpperDenied = "另有上级目录访问限制，无法确认测试目录是否存在。只记录路径受限。\n"
)

func uiVerdictText(flag bool) string {
	if flag {
		return uiVerdictYes
	}
	return uiVerdictNo
}

// uiWriteVerdictSummary writes the exact byte-for-byte output of verdict.summary()
// directly into dst without fmt.Sprintf reflection or intermediate allocations.
func uiWriteVerdictSummary(dst *strings.Builder, v verdict) {
	if v.upperDenied {
		dst.WriteString(uiVerdictUpperDenied)
	}
	dst.WriteString("01  当前为标准账户       ")
	dst.WriteString(uiVerdictText(v.standard))
	dst.WriteString("\n02  两个本地用户目录不同 ")
	dst.WriteString(uiVerdictText(v.separate))
	dst.WriteString("\n03  测试路径拒绝读取     ")
	dst.WriteString(uiVerdictText(v.blocked))
	dst.WriteString("\n04  本人工作区可读写     ")
	dst.WriteString(uiVerdictText(v.control))
	dst.WriteByte('\n')
}

// uiRenderReportShare formats the sanitized plain-text share summary with a
// single pre-sized strings.Builder and 1 allocation total.
func uiRenderReportShare(q inspection, v verdict, now time.Time) string {
	includeLive := q.live.Share != "" && q.valid(q.liveAt, now)
	includeKit := q.kit != "" && q.valid(q.kitAt, now)

	capHint := 320 + len(q.local.Share) + len(uiReportHeadNote) + len(uiReportFootNote)
	if includeLive {
		capHint += len(uiReportLiveHdr) + len(q.live.Share)
	}
	if includeKit {
		capHint += len(uiReportKitHdr) + len(q.kit)
	}
	var b strings.Builder
	b.Grow(capHint)
	b.WriteString("本次权限复查\n")
	uiWriteVerdictSummary(&b, v)
	b.WriteByte('\n')
	b.WriteString(q.local.Share)
	b.WriteString(uiReportHeadNote)
	if includeLive {
		b.WriteString(uiReportLiveHdr)
		b.WriteString(q.live.Share)
	}
	if includeKit {
		b.WriteString(uiReportKitHdr)
		b.WriteString(q.kit)
	}
	b.WriteString(uiReportFootNote)
	return b.String()
}

// uiRenderReportHTML builds the complete offline HTML summary in a single
// pre-sized strings.Builder (1 allocation total) while matching html.EscapeString.
func uiRenderReportHTML(q inspection, v verdict, now time.Time) string {
	includeLive := q.live.Share != "" && q.valid(q.liveAt, now)
	includeKit := q.kit != "" && q.valid(q.kitAt, now)

	est := len(uiReportHTMLHead) + len(uiReportHTMLTail) + 352 +
		len(q.local.Share) + len(uiReportHeadNote) + len(uiReportFootNote)
	if includeLive {
		est += len(uiReportLiveHdr) + len(q.live.Share)
	}
	if includeKit {
		est += len(uiReportKitHdr) + len(q.kit)
	}
	var b strings.Builder
	b.Grow(est)
	b.WriteString(uiReportHTMLHead)
	b.WriteString("本次权限复查\n")
	uiWriteVerdictSummary(&b, v)
	b.WriteByte('\n')
	uiWriteHTMLEscaped(&b, q.local.Share)
	b.WriteString(uiReportHeadNote)
	if includeLive {
		b.WriteString(uiReportLiveHdr)
		uiWriteHTMLEscaped(&b, q.live.Share)
	}
	if includeKit {
		b.WriteString(uiReportKitHdr)
		uiWriteHTMLEscaped(&b, q.kit)
	}
	b.WriteString(uiReportFootNote)
	b.WriteString(uiReportHTMLTail)
	return b.String()
}

// uiWriteHTMLEscaped matches Go stdlib html.EscapeString escaping rules
// (&, ', <, >, ") with a fast zero-escape path and zero intermediate allocs.
func uiWriteHTMLEscaped(dst *strings.Builder, s string) {
	if !strings.ContainsAny(s, "&'<>\"") {
		dst.WriteString(s)
		return
	}
	last := 0
	for i := 0; i < len(s); i++ {
		var esc string
		switch s[i] {
		case '&':
			esc = "&amp;"
		case '\'':
			esc = "&#39;"
		case '<':
			esc = "&lt;"
		case '>':
			esc = "&gt;"
		case '"':
			esc = "&#34;"
		default:
			continue
		}
		if i > last {
			dst.WriteString(s[last:i])
		}
		dst.WriteString(esc)
		last = i + 1
	}
	if last < len(s) {
		dst.WriteString(s[last:])
	}
}
