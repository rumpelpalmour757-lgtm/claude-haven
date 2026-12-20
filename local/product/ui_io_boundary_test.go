package main

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestUILineByteBoundary(t *testing.T) {
	for _, size := range []int{0, 16, 4095, 4096, 4097, 8192} {
		for _, ending := range []string{"\n", "\r\n", ""} {
			for _, n := range []int{4094, 4095, 4096, 4097, 4098, 131072} {
				body := strings.Repeat("x", n-3) + "测"
				input := body + ending
				if ending != "" {
					input += "20\r\n"
				}
				var src io.Reader = strings.NewReader(input)
				if size != 0 {
					src = bufio.NewReaderSize(src, size)
				}
				r := newUILineReader(src)
				got, long, eof := r.readLine()
				want := body
				if n > uiMaxInputBytes {
					want = ""
				}
				if eof || long != (n > uiMaxInputBytes) || got != want {
					t.Errorf("buffer=%d bytes=%d ending=%q: got length=%d long=%t eof=%t", size, n, ending, len(got), long, eof)
				}
				if ending != "" {
					if next, over, end := r.readLine(); next != "20" || over || end {
						t.Fatalf("lost following command: buffer=%d bytes=%d ending=%q", size, n, ending)
					}
				}
				if last, over, end := r.readLine(); last != "" || over || !end {
					t.Fatal("expected clean EOF")
				}
			}
		}
	}
}

func TestUILineRejectsPaddedConfirmation(t *testing.T) {
	for _, ending := range []string{"\n", "\r\n", ""} {
		src := strings.NewReader(strings.Repeat(" ", uiMaxInputBytes) + "1" + ending)
		r := newUILineReader(bufio.NewReaderSize(src, 8192))
		if s, long, eof := r.readLine(); s != "" || !long || eof {
			t.Errorf("padded confirmation not rejected for ending=%q", ending)
		}
	}
}

func TestUILineRejectsReadError(t *testing.T) {
	src := io.MultiReader(strings.NewReader("1"), iotest.ErrReader(errors.New("read failed")))
	if s, _, eof := newUILineReader(src).readLine(); s != "" || !eof {
		t.Fatal("partial confirmation accepted after input failure")
	}
}
