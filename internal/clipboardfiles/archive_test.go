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
