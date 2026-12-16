package clipboardfiles

import (
	"archive/tar"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type r3HistCountingReader struct {
	r io.Reader
	n int64
}

func (c *r3HistCountingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// L-09 (scaled evidence, not a full reproduction). A full test of a "sane"
// total cap would have to write more than the per-file limit (2 GiB) to disk,
// which this environment rules out (>200 MB). This scaled case shows what the
// code itself shows: read() keeps no running total and counts only top-level
// names toward SelectionLimit, so nested entries and their sizes accumulate
// without any bound. The test passes when the scaled archive is accepted; it
// records evidence and is not counted as a reproduction.
func TestR3Hist_L09_ScaledCase_ReadKeepsNoTotalAccounting(t *testing.T) {
	const nested = 128             // more than SelectionLimit (100)
	const perFile = 512 << 10      // 512 KiB each, far below FileLimit
	const total = nested * perFile // 64 MiB written to a temporary directory
	if nested <= SelectionLimit {
		t.Fatal("scaled case must exceed SelectionLimit")
	}
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		err := tw.WriteHeader(&tar.Header{Name: "bundle/", Typeflag: tar.TypeDir, Mode: 0700})
		zeros := make([]byte, perFile)
		for i := 0; err == nil && i < nested; i++ {
			err = tw.WriteHeader(&tar.Header{Name: fmt.Sprintf("bundle/part-%04d.bin", i), Typeflag: tar.TypeReg, Mode: 0600, Size: perFile})
			if err == nil {
				_, err = tw.Write(zeros)
			}
		}
		if err == nil {
			err = tw.Close()
		}
		_ = pw.CloseWithError(err)
	}()
	counter := &r3HistCountingReader{r: pr}
	base := t.TempDir()
	directory := func() (string, error) { return os.MkdirTemp(base, "cage-clipboard-") }
	paths, err := read(counter, directory)
	if err != nil {
		t.Fatalf("scaled archive refused (unexpected for the evidence case): %v", err)
	}
	var files int
	var bytes int64
	_ = filepath.Walk(filepath.Dir(paths[0]), func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			files++
			bytes += info.Size()
		}
		return nil
	})
	t.Logf("read() accepted %d top-level path(s), %d nested regular files, %d bytes written, %d archive bytes consumed", len(paths), files, bytes, counter.n)
	t.Logf("limits in code: FileLimit=%d per entry, SelectionLimit=%d top-level names only; no running total exists", FileLimit, SelectionLimit)
	t.Logf("computed upper bound implied by code: unbounded (nested entries are not counted, each may be up to FileLimit)")
	if files != nested || bytes != total {
		t.Fatalf("scaled archive was not fully written: files=%d bytes=%d", files, bytes)
	}
}
