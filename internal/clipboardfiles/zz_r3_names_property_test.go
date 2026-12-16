package clipboardfiles

// Haven R3 independent property test (#8, M3), for the fixed version only
// (needs validNameOn). Seeded random names; a failure prints the seed and
// the failing sample so it can be replayed with R3_SEED.

import (
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func r3Seed(t *testing.T) int64 {
	if s := os.Getenv("R3_SEED"); s != "" {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	return 20261216
}

var r3Alphabet = []rune("abcXYZ019 ._-()报告é😀$:<>\"|?*/\\\u061c\u200e\u200f\u202a\u202e\u2066\u2069\u0001\u007f\u200b\u200d\ufeff\u2028\u0085\u00ad")

func TestR3NamePropertiesSeeded(t *testing.T) {
	seed := r3Seed(t)
	rng := rand.New(rand.NewSource(seed))
	for i := 0; i < 20000; i++ {
		n := 1 + rng.Intn(12)
		var b strings.Builder
		for j := 0; j < n; j++ {
			b.WriteRune(r3Alphabet[rng.Intn(len(r3Alphabet))])
		}
		name := b.String()
		other, windows := validNameOn(name, false), validNameOn(name, true)
		if windows && !other {
			t.Fatalf("seed %d sample %d %q: accepted on Windows but not elsewhere", seed, i, name)
		}
		if other {
			for _, r := range name {
				if bidiControl(r) || r < 32 || r == 127 || r == '/' || r == '\\' {
					t.Fatalf("seed %d sample %d %q: accepted with U+%04X", seed, i, name, r)
				}
			}
			if !utf8.ValidString(name) {
				t.Fatalf("seed %d sample %d %q: accepted invalid UTF-8", seed, i, name)
			}
		}
		if windows {
			if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || strings.ContainsAny(name, `<>:"|?*`) {
				t.Fatalf("seed %d sample %d %q: Windows would rewrite this name", seed, i, name)
			}
		}
	}
}

func TestR3WindowsDeviceAndTrailingNames(t *testing.T) {
	refused := []string{"CON", "con.txt", "Nul.tar.gz", "AUX ", "PRN.", "COM1", "com9.log", "LPT1 .txt", "COM¹", "LPT³.txt", "CONIN$", "conout$.x", "tool.exe ", "tool.exe.", "a:b", "a?b", "a*b", "a|b", "a<b", "a>b", "a\"b"}
	for _, name := range refused {
		if validNameOn(name, true) {
			t.Errorf("Windows rules accepted %q", name)
		}
	}
	accepted := []string{"CONSOLE.txt", "COM10", "LPT", "COMa", "nullable.txt", "auxiliary.md", "con-tract.pdf", ".hidden", "a.b.c"}
	for _, name := range accepted {
		if !validNameOn(name, true) {
			t.Errorf("Windows rules refused ordinary name %q", name)
		}
	}
}

// Characters the fix leaves allowed. Recorded, not asserted: they are outside
// the bidi rule but can hide or reorder text in some file managers.
func TestR3RecordUncoveredInvisibleCharacters(t *testing.T) {
	for _, r := range []rune{'\u200b', '\u200c', '\u200d', '\ufeff', '\u2028', '\u2029', '\u0085', '\u00ad', '\u180e', '\u3164', '\u2800', '\ufe0f'} {
		name := "report" + string(r) + ".pdf.exe"
		t.Logf("U+%04X accepted elsewhere=%v windows=%v", r, validNameOn(name, false), validNameOn(name, true))
	}
}
