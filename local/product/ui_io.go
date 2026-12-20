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
	// Reserve room for CRLF even when the terminator straddles two reads.
	// Count bytes before trimming spaces, including for pre-buffered readers.
	var line [uiMaxInputBytes + 2]byte
	n := 0
	for {
		part, err := lr.r.ReadSlice('\n')
		if !overlong {
			copied := copy(line[n:], part)
			n += copied
			overlong = copied != len(part)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue // Drain through the end of this line only.
		}
		if err != nil {
			lr.eof = true
			if !errors.Is(err, io.EOF) || n == 0 {
				return "", false, true
			}
		} else if !overlong {
			n-- // LF
			if n > 0 && line[n-1] == '\r' {
				n--
			}
		}
		if overlong || n > uiMaxInputBytes {
			return "", true, false
		}
		return trimLineBytes(line[:n]), false, false
	}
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
