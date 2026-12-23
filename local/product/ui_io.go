package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

const uiMaxInputBytes = 4096

// uiLineReader reads interactive terminal lines with a strict per-line byte
// ceiling so pasted or synthetic inputs larger than 64 KiB never wedge the
// session (unlike bufio.Scanner's ErrTooLong) and never allocate unbounded RAM.
type uiLineReader struct {
	r   *bufio.Reader
	eof bool
}

func newUILineReader(r io.Reader) *uiLineReader {
	if br, ok := r.(*bufio.Reader); ok {
		return &uiLineReader{r: br}
	}
	return &uiLineReader{r: bufio.NewReaderSize(r, uiMaxInputBytes)}
}

// readLine returns the trimmed line text, whether the line exceeded
// uiMaxInputBytes (in which case the remainder up to '\n' was safely drained),
// and whether EOF was reached before any bytes were read.
func (lr *uiLineReader) readLine() (text string, overlong bool, eof bool) {
	if lr.eof {
		return "", false, true
	}
	chunk, err := lr.r.ReadSlice('\n')
	if err == nil {
		return trimLineBytes(chunk), false, false
	}
	if errors.Is(err, io.EOF) {
		lr.eof = true
		if len(chunk) == 0 {
			return "", false, true
		}
		return trimLineBytes(chunk), false, false
	}
	if !errors.Is(err, bufio.ErrBufferFull) {
		lr.eof = true
		return "", false, true
	}

	// Accumulate up to uiMaxInputBytes; if still not terminated by '\n',
	// drain the remainder of the line in fixed chunks with zero heap growth.
	var acc [uiMaxInputBytes]byte
	n := copy(acc[:], chunk)
	exceeded := len(chunk) > uiMaxInputBytes
	for {
		more, merr := lr.r.ReadSlice('\n')
		if !exceeded {
			if n+len(more) > uiMaxInputBytes {
				exceeded = true
			} else {
				n += copy(acc[n:], more)
			}
		}
		if merr == nil {
			break
		}
		if errors.Is(merr, io.EOF) {
			lr.eof = true
			break
		}
		if !errors.Is(merr, bufio.ErrBufferFull) {
			lr.eof = true
			return "", exceeded, true
		}
	}
	if exceeded {
		return "", true, false
	}
	return trimLineBytes(acc[:n]), false, false
}

func trimLineBytes(b []byte) string {
	// Trim trailing CR/LF first, then standard whitespace matching strings.TrimSpace
	// for ASCII fast-path and Unicode whitespace via bytes.TrimSpace.
	start := 0
	end := len(b)
	for start < end {
		c := b[start]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f' {
			start++
			continue
		}
		if c >= 0x80 {
			return string(bytes.TrimSpace(b[start:end]))
		}
		break
	}
	for end > start {
		c := b[end-1]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f' {
			end--
			continue
		}
		if c >= 0x80 {
			return string(bytes.TrimSpace(b[start:end]))
		}
		break
	}
	if start == end {
		return ""
	}
	return string(b[start:end])
}
