package diagnostics

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRedactQuotedFieldsAndEscapedPaths(t *testing.T) {
	cases := []struct{ input, keep string }{
		{`C:\Users\MaskMe 失败`, "失败"},
		{`/home/MaskMe/workspace permission denied`, "permission denied"},
		{`/home/fixture/report MaskMe.txt access denied`, "access denied"},
		{`C:\Users\fixture\my report MaskMe.doc 权限不足`, "权限不足"},
		{`/home/fixture/report MaskMe，读取失败`, "读取失败"},
		{`「token」：「draft MaskMe」，读取失败`, "读取失败"},
		{`「token」：MaskMe，读取失败`, "读取失败"},
		{`『password』：『MaskMe』，读取失败`, "读取失败"},
		{`＂token＂：＂draft MaskMe＂，读取失败`, "读取失败"},
		{`{"token":"draft \"quote\" MaskMe","code":42}`, `"code":42`},
		{`token="draft MaskMe`, ""},
		{`"token":"MaskMe`, ""},
		{`token='draft MaskMe`, ""},
		{`token=“draft MaskMe`, ""},
		{`token=「draft MaskMe`, ""},
		{`"\\server\share\report MaskMe"，读取失败`, "读取失败"},
		{`"/home/test/report MaskMe"，读取失败`, "读取失败"},
		{`"C:\Users\test\report.doc MaskMe" access denied`, "access denied"},
		{`C:\Users\test\report MaskMe，读取失败`, "读取失败"},
		{`C:\Users\First MaskMe\file.txt access denied`, "access denied"},
		{`C:\\Users\\First MaskMe\\file.txt，请重试`, "请重试"},
		{`{"path":"C:\\Users\\MaskMe\\doc.txt","code":42}`, `"code":42`},
		{`file:///C:/Users/MaskMe/.claude 失败`, "失败"},
		{`file:///D:/Users/First MaskMe/doc.txt failed`, "failed"},
		{`file:///D:/Users/First%20MaskMe/doc.txt failed`, "failed"},
		{`"file:///D:/Users/test/report MaskMe" and "/home/test/draft MaskMe"`, " and "},
		{`"C:\Users\Example\report draft，MaskMe.txt" access denied`, "access denied"},
		{`「/home/example/report draft，MaskMe.txt」，请重试`, "请重试"},
		{`"C:\Users\Example\report draft，MaskMe" access denied`, "access denied"},
	}
	var input, expected strings.Builder
	for _, tc := range cases {
		msg := "错误：" + tc.input
		got := Redact(msg)
		if strings.Contains(got, "MaskMe") || !strings.HasPrefix(got, "错误：") ||
			!strings.Contains(got, tc.keep) || Redact(got) != got {
			t.Errorf("bad fallback for %q: %q", msg, got)
		}
		input.WriteString(msg + "\n")
		expected.WriteString(got + "\n")
	}
	for _, msg := range []string{"错误：任务名称「MaskMe」，保留说明", "诊断编号=MaskMe", "status=502 retry pending"} {
		if got := Redact(msg); got != msg {
			t.Errorf("changed public text %q to %q", msg, got)
		}
	}
	t.Run("guest", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("guest uses POSIX signal handling")
		}
		python, err := exec.LookPath("python3")
		if err != nil {
			t.Skip("python3 is unavailable")
		}
		script := filepath.Join(t.TempDir(), "guest.py")
		if err := os.WriteFile(script, []byte(GuestRunner()), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(python, "-I", script, python, "-I", "-c", "import sys; sys.stdout.buffer.write(sys.stdin.buffer.read())")
		cmd.Stdin = strings.NewReader(input.String())
		got, err := cmd.CombinedOutput()
		if err != nil || string(got) != expected.String() {
			t.Fatalf("guest differs from host: %v, %q", err, got)
		}
	})
}

func TestRedactSplitInputsBeforeStorageAndExport(t *testing.T) {
	const msg = `错误：「token」：「draft MaskMe」，{"path":"C:\\Users\\MaskMe\\file.txt"}，请重试`
	store := New(t.TempDir())
	var sink strings.Builder
	stream := NewStream(store, "test", "warn", func(line string) { sink.WriteString(line) })
	for _, b := range []byte(msg) {
		if _, err := stream.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	check := func(channel, text string) {
		t.Helper()
		if strings.Contains(text, "MaskMe") || !strings.Contains(text, "错误：") || !strings.Contains(text, "请重试") {
			t.Errorf("unexpected %s message %q", channel, text)
		}
	}
	check("sink", sink.String())
	events := readEvents(t, store)
	if len(events) != 1 {
		t.Fatalf("got %d events, want one", len(events))
	}
	check("stored", events[0].Message)
	var out bytes.Buffer
	if err := store.Export(&out, "test", []byte(msg), "ok"); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"logs/events.jsonl", "guest/services.log"} {
		f, err := z.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		check(name, string(b))
	}
}
