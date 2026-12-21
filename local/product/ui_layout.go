package main

import (
	"havenlocal/internal/term"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

const (
	uiTierUltraNarrow = iota // width < 38  (e.g. 32 cols)
	uiTierNarrow             // 38..53      (e.g. 40 cols)
	uiTierMedium             // 54..79      (e.g. 60 cols)
	uiTierStandard           // 80..95      (e.g. 80 cols)
	uiTierWide               // >= 96       (e.g. 120 cols)
	uiTierCount
)

func uiWidthTier(width int) int {
	switch {
	case width <= 0:
		return uiTierStandard
	case width < 38:
		return uiTierUltraNarrow
	case width < 54:
		return uiTierNarrow
	case width < 80:
		return uiTierMedium
	case width < 96:
		return uiTierStandard
	default:
		return uiTierWide
	}
}

func uiEffectiveWidth(width int) int {
	if width <= 0 {
		return 80
	}
	if width < 28 {
		return 28
	}
	if width > 120 {
		return 120
	}
	return width
}

// uiDetectTerminalWidth queries the live terminal width on each menu render so
// terminal resizes take effect immediately without caching mutable OS state.
func uiDetectTerminalWidth(fd int) int {
	if w, _, err := term.GetSize(fd); err == nil && w > 0 {
		return w
	}
	if raw := os.Getenv("COLUMNS"); raw != "" {
		if w, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && w > 0 {
			return w
		}
	}
	return 80
}

// uiRuneWidth estimates East-Asian monospace display width (2 for CJK/fullwidth,
// 0 for combining/control, 1 otherwise).
func uiRuneWidth(r rune) int {
	if r < 0x20 || r == 0x7f || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	switch {
	case r >= 0x1100 && r <= 0x115f,
		r == 0x2329 || r == 0x232a,
		r >= 0x2e80 && r <= 0x303e,
		r >= 0x3040 && r <= 0x3247,
		r >= 0x3250 && r <= 0x4dbf,
		r >= 0x4e00 && r <= 0xa4c6,
		r >= 0xa960 && r <= 0xa97c,
		r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe10 && r <= 0xfe19,
		r >= 0xfe30 && r <= 0xfe6b,
		r >= 0xff01 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1f9ff,
		r >= 0x20000 && r <= 0x3fffd:
		return 2
	default:
		return 1
	}
}

func uiDisplayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += uiRuneWidth(r)
	}
	return w
}

// uiWrapParagraph wraps a single paragraph (which may contain '\n') to fit
// within maxCols display columns while indenting lines by indent.
func uiWrapParagraph(text string, maxCols int, indent string) string {
	maxCols = uiEffectiveWidth(maxCols)
	indentW := uiDisplayWidth(indent)
	limit := maxCols - indentW
	if limit < 12 {
		limit = 12
	}
	if !strings.ContainsRune(text, '\n') && uiDisplayWidth(text) <= limit {
		if indent == "" {
			return text
		}
		return indent + text
	}
	var out strings.Builder
	out.Grow(len(text) + 32)
	lines := strings.Split(text, "\n")
	for li, raw := range lines {
		if li > 0 {
			out.WriteByte('\n')
		}
		if raw == "" {
			continue
		}
		if uiDisplayWidth(raw) <= limit {
			out.WriteString(indent)
			out.WriteString(raw)
			continue
		}
		out.WriteString(indent)
		curW := 0
		runes := []rune(raw)
		for i := 0; i < len(runes); {
			// Keep contiguous ASCII alphanumeric/version/number runs together
			// when they fit on one line so "0.5.0" or "20" never splits across lines.
			if uiIsASCIIWord(runes[i]) {
				j := i + 1
				for j < len(runes) && uiIsASCIIWord(runes[j]) {
					j++
				}
				wordW := j - i
				if wordW <= limit && curW > 0 && curW+wordW > limit {
					out.WriteByte('\n')
					out.WriteString(indent)
					curW = 0
				}
				for k := i; k < j; k++ {
					if curW > 0 && curW+1 > limit {
						out.WriteByte('\n')
						out.WriteString(indent)
						curW = 0
					}
					out.WriteRune(runes[k])
					curW++
				}
				i = j
				continue
			}
			rw := uiRuneWidth(runes[i])
			// Avoid stranding an opening CJK bracket alone at line end.
			if runes[i] == '（' && curW > 0 && curW+rw+2 > limit {
				out.WriteByte('\n')
				out.WriteString(indent)
				curW = 0
			}
			if curW > 0 && curW+rw > limit {
				out.WriteByte('\n')
				out.WriteString(indent)
				curW = 0
				if runes[i] == ' ' {
					i++
					continue
				}
			}
			out.WriteRune(runes[i])
			curW += rw
			i++
		}
	}
	return out.String()
}

func uiIsASCIIWord(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '.' || r == '-' || r == '_'
}

var (
	uiMenuCacheOnce sync.Once
	uiMenuCache     [uiTierCount]string
	uiBannerCache   [uiTierCount]string
)

// uiInitStaticLayouts precomputes ONLY immutable static menu & header strings
// per terminal width tier. No account, role, permission, network, login, or
// recovery state is ever cached here.
func uiInitStaticLayouts() {
	uiMenuCacheOnce.Do(func() {
		kv := uiKitVersion()
		// Cached text must fit the smallest terminal in its tier.
		uiBannerCache[uiTierUltraNarrow] = buildUIBanner(28)
		uiBannerCache[uiTierNarrow] = buildUIBanner(38)
		uiBannerCache[uiTierMedium] = buildUIBanner(54)
		uiBannerCache[uiTierStandard] = buildUIBanner(80)
		uiBannerCache[uiTierWide] = buildUIBanner(96)

		uiMenuCache[uiTierUltraNarrow] = buildUIMenuUltraNarrow(kv)
		uiMenuCache[uiTierNarrow] = buildUIMenuNarrow(kv)
		uiMenuCache[uiTierMedium] = buildUIMenuMedium(kv)
		uiMenuCache[uiTierStandard] = buildUIMenuStandard(kv)
		uiMenuCache[uiTierWide] = buildUIMenuWide(kv)
	})
}

func buildUIBanner(width int) string {
	var b strings.Builder
	b.WriteByte('\n')
	switch {
	case width < 38:
		b.WriteString("HAVEN LOCAL " + version + " · 修订 3\n")
		b.WriteString(uiWrapParagraph("本机工作区 · 内部测试版。系统限制仅针对可归属连接，不能证明全部离线。", width, ""))
		b.WriteByte('\n')
		b.WriteString(uiWrapParagraph("18 查控制，19 双账户验收，20 只读查角色（不可互相代替）。", width, ""))
		b.WriteByte('\n')
	case width < 54:
		b.WriteString("HAVEN / LOCAL " + version + " · 修订 3 · 测试版\n")
		b.WriteString(uiWrapParagraph("系统限制仅针对可归属的连接，不能证明全部离线。18 查控制，19 双账户验收，20 只读查角色（三者不可互相代替）。", width, ""))
		b.WriteByte('\n')
	case width < 80:
		b.WriteString("  HAVEN / LOCAL  " + version + "  本机工作区 · 修订 3 · 测试版\n")
		b.WriteString(uiWrapParagraph("内部测试。系统限制仅针对可归属的连接，不能证明全部离线。18 查控制，19 双账户验收，20 只读查角色（不可互相代替）。", width, "  "))
		b.WriteByte('\n')
	default:
		b.WriteString("  HAVEN   /   LOCAL      " + version + "      本机工作区   ·   修订 3  ·  测试版\n")
		b.WriteString(uiWrapParagraph("内部测试。系统限制仅针对可归属的连接，不能证明全部离线。18 查控制，19 双账户验收，20 只读查角色（三者不可互相代替）。", width, "  "))
		b.WriteByte('\n')
	}
	return b.String()
}

func buildUIMenuWide(kv string) string {
	var b strings.Builder
	b.Grow(700)
	b.WriteString("  网络  18  工作账户网络限制      19  双账户联网验收       20  只读查看账户角色\n")
	b.WriteString("  准备   1  主账户准备样本         2  打开账户设置          7  重置会话标记\n")
	b.WriteString("  工作   3  检查并打开工作区       4  Claude 桌面版         5  Claude Code\n")
	b.WriteString("  检查   8  网络和时区             9  联网抽检             10  环境包 ")
	b.WriteString(kv)
	b.WriteString(" · 16 项\n")
	b.WriteString("        11  上下文分析            17  日期与时间设置        6  导出脱敏摘要\n")
	b.WriteString("  备份  12  创建加密备份          13  验证备份             14  解密到新目录\n")
	b.WriteString("  维护  15  暂存两类缓存          16  撤回暂存              0  退出\n")
	return b.String()
}

func buildUIMenuStandard(kv string) string {
	// The third column has room for six cells at the 80-column minimum.
	if uiDisplayWidth(kv) > 6 {
		return buildUIMenuMedium(kv)
	}
	var b strings.Builder
	b.Grow(680)
	b.WriteString("  网络  18  工作账户网络限制    19  双账户联网验收     20  只读查看账户角色\n")
	b.WriteString("  准备   1  主账户准备样本       2  打开账户设置        7  重置会话标记\n")
	b.WriteString("  工作   3  检查并打开工作区     4  Claude 桌面版       5  Claude Code\n")
	b.WriteString("  检查   8  网络和时区           9  联网抽检           10  环境包 ")
	b.WriteString(kv)
	b.WriteString(" · 16 项\n")
	b.WriteString("        11  上下文分析          17  日期与时间设置      6  导出脱敏摘要\n")
	b.WriteString("  备份  12  创建加密备份        13  验证备份           14  解密到新目录\n")
	b.WriteString("  维护  15  暂存两类缓存        16  撤回暂存            0  退出\n")
	return b.String()
}

func buildUIMenuMedium(kv string) string {
	var b strings.Builder
	b.Grow(720)
	b.WriteString("  [网络] 18 工作账户网络限制    19 双账户联网验收\n")
	b.WriteString("         20 只读查看账户角色\n")
	b.WriteString("  [准备]  1 主账户准备样本       2 打开账户设置\n")
	b.WriteString("          7 重置会话标记\n")
	b.WriteString("  [工作]  3 检查并打开工作区     4 Claude 桌面版\n")
	b.WriteString("          5 Claude Code\n")
	b.WriteString("  [检查]  8 网络和时区           9 联网抽检\n")
	b.WriteString("         10 环境包 ")
	b.WriteString(kv)
	b.WriteString(" · 16 项  11 上下文分析\n")
	b.WriteString("         17 日期与时间设置       6 导出脱敏摘要\n")
	b.WriteString("  [备份] 12 创建加密备份        13 验证备份\n")
	b.WriteString("         14 解密到新目录\n")
	b.WriteString("  [维护] 15 暂存两类缓存        16 撤回暂存\n")
	b.WriteString("          0 退出\n")
	return b.String()
}

func buildUIMenuNarrow(kv string) string {
	var b strings.Builder
	b.Grow(640)
	b.WriteString("[网络与角色]\n")
	b.WriteString(" 18 工作账户网络限制\n")
	b.WriteString(" 19 双账户联网验收\n")
	b.WriteString(" 20 只读查看账户角色\n")
	b.WriteString("[账户准备与工作区]\n")
	b.WriteString("  1 主账户准备样本\n")
	b.WriteString("  2 打开账户设置\n")
	b.WriteString("  7 重置会话标记\n")
	b.WriteString("  3 检查并打开工作区\n")
	b.WriteString("  4 Claude 桌面版\n")
	b.WriteString("  5 Claude Code\n")
	b.WriteString("[检查与导出]\n")
	b.WriteString("  8 网络和时区\n")
	b.WriteString("  9 联网抽检\n")
	b.WriteString(" 10 环境包 ")
	b.WriteString(kv)
	b.WriteString(" · 16 项\n")
	b.WriteString(" 11 上下文分析\n")
	b.WriteString(" 17 日期与时间设置\n")
	b.WriteString("  6 导出脱敏摘要\n")
	b.WriteString("[备份与维护]\n")
	b.WriteString(" 12 创建加密备份\n")
	b.WriteString(" 13 验证备份\n")
	b.WriteString(" 14 解密到新目录\n")
	b.WriteString(" 15 暂存两类缓存\n")
	b.WriteString(" 16 撤回暂存\n")
	b.WriteString("  0 退出\n")
	return b.String()
}

func buildUIMenuUltraNarrow(kv string) string {
	var b strings.Builder
	b.Grow(560)
	b.WriteString("18 工作账户网络限制\n")
	b.WriteString("19 双账户联网验收\n")
	b.WriteString("20 只读查看账户角色\n")
	b.WriteString(" 1 主账户准备样本\n")
	b.WriteString(" 2 打开账户设置\n")
	b.WriteString(" 7 重置会话标记\n")
	b.WriteString(" 3 检查并打开工作区\n")
	b.WriteString(" 4 Claude 桌面版\n")
	b.WriteString(" 5 Claude Code\n")
	b.WriteString(" 8 网络和时区\n")
	b.WriteString(" 9 联网抽检\n")
	b.WriteString("10 环境包 ")
	b.WriteString(kv)
	b.WriteString("·16项\n")
	b.WriteString("11 上下文分析\n")
	b.WriteString("17 日期与时间设置\n")
	b.WriteString(" 6 导出脱敏摘要\n")
	b.WriteString("12 创建加密备份\n")
	b.WriteString("13 验证备份\n")
	b.WriteString("14 解密到新目录\n")
	b.WriteString("15 暂存两类缓存\n")
	b.WriteString("16 撤回暂存\n")
	b.WriteString(" 0 退出\n")
	return b.String()
}

func uiBannerForWidth(width int) string {
	uiInitStaticLayouts()
	return uiBannerCache[uiWidthTier(width)]
}

func uiMenuForWidth(width int) string {
	uiInitStaticLayouts()
	return uiMenuCache[uiWidthTier(width)]
}

func uiPromptForWidth(width int) string {
	if width > 0 && width < 54 {
		return "选择编号 › "
	}
	return "  选择编号 › "
}
