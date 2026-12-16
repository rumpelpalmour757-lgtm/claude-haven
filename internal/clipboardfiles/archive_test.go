package clipboardfiles

import "testing"

func TestValidNameRejectsBidirectionalControls(t *testing.T) {
	for _, name := range []string{
		"report\u202efdp.exe", // RIGHT-TO-LEFT OVERRIDE
		"invoice\u202dexe.pdf",
		"a\u2066b.txt", "a\u2069b.txt",
		"a\u200fb.txt", "a\u200eb.txt", "a\u061cb.txt",
	} {
		if validName(name) {
			t.Errorf("accepted %q", name)
		}
	}
	for _, name := range []string{"报告.pdf", "تقرير.pdf", "notes v2.txt", "\u05d3\u05d5\u05d7.docx"} {
		if !validName(name) {
			t.Errorf("refused %q", name)
		}
	}
}

func TestWindowsNamesThatWouldBeRewrittenAreRefused(t *testing.T) {
	for _, name := range []string{
		"tool.exe ", "tool.exe.", "report.pdf...", // Win32 drops the trailing dot or space
		"NUL", "nul.txt", "Con", "AUX.tar.gz", "PRN", "CON .txt", "conin$", "CONOUT$.log",
		"COM1", "com9.log", "LPT1", "lpt0.txt", "COM\u00b9", "LPT\u00b3.bin",
		"a?b.txt", "a*b", "a|b", "a<b", "a>b", "a\"b", "a:b",
	} {
		if validNameOn(name, true) {
			t.Errorf("accepted %q on Windows", name)
		}
	}
	for _, name := range []string{"COM10", "LPT", "console.txt", "nullable.go", "auxiliary.md", ".gitignore", "my file.txt", " leading.txt", "报告.pdf"} {
		if !validNameOn(name, true) {
			t.Errorf("refused %q on Windows", name)
		}
	}
	// Linux and macOS store these names exactly as written.
	for _, name := range []string{"tool.exe ", "notes.", "aux.c", "nul.txt", "a?b"} {
		if !validNameOn(name, false) {
			t.Errorf("refused %q outside Windows", name)
		}
	}
}
