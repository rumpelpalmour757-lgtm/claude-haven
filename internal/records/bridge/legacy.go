// Package bridge models a read-only source and a disposable local mirror.
package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Lee-xeo/Claude-Cage/internal/records"
)

const Key = "catalog"

var (
	ErrInvalid = errors.New("invalid source list")
	ErrScope   = errors.New("different space")
)

// The caller provides an independent store per space and owns Close.
type Store interface {
	Read(string) (records.Record, error)
	Create(string, []byte) (records.Record, error)
	Update(string, uint64, func([]byte) ([]byte, error)) (records.Record, error)
}

type View struct {
	Rows    []Row   `json:"rows"`
	Current *string `json:"current"`
}
type Row struct {
	ID       string `json:"id"`
	Code     string `json:"code"`
	Label    string `json:"label"`
	Detail   string `json:"detail"`
	Disabled bool   `json:"disabled"`
}

// object rejects ambiguous repeated keys and reads known names exactly.
// Unknown fields stay in the original bytes. They are never part of View.
func object(raw []byte) (map[string]json.RawMessage, error) {
	if !json.Valid(raw) {
		return nil, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return nil, ErrInvalid
	}
	m := make(map[string]json.RawMessage)
	for d.More() {
		tok, err := d.Token()
		name, ok := tok.(string)
		if err != nil || !ok || m[name] != nil {
			return nil, ErrInvalid
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return nil, ErrInvalid
		}
		m[name] = v
	}
	return m, nil
}

// badSurrogate reports whether an identity value is a JSON string whose text
// holds a UTF-16 surrogate escape outside a high-low pair: a lone high, a lone
// low, or a high not followed by a low. It reads the raw bytes, because
// decoding turns such an escape into U+FFFD and loses the difference from a
// genuine U+FFFD. Other escapes, including an escaped backslash, are skipped
// whole. Values that are not strings are left to the field checks.
func badSurrogate(v json.RawMessage) bool {
	s := bytes.TrimSpace(v)
	if len(s) < 2 || s[0] != '"' {
		return false
	}
	s = s[1 : len(s)-1]
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] != 'u' {
			i += 2
			continue
		}
		u, ok := unit(s, i)
		if !ok || (u >= 0xDC00 && u <= 0xDFFF) {
			return true
		}
		i += 6
		if u >= 0xD800 && u <= 0xDBFF {
			low, ok := unit(s, i)
			if !ok || low < 0xDC00 || low > 0xDFFF {
				return true
			}
			i += 6
		}
	}
	return false
}

// unit reads the \uXXXX escape that starts at s[i].
func unit(s []byte, i int) (rune, bool) {
	if i+6 > len(s) || s[i] != '\\' || s[i+1] != 'u' {
		return 0, false
	}
	var r rune
	for _, c := range s[i+2 : i+6] {
		switch {
		case '0' <= c && c <= '9':
			r = r<<4 | rune(c-'0')
		case 'a' <= c && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case 'A' <= c && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}
func field(m map[string]json.RawMessage, k string, dst any) bool {
	v := m[k]
	return len(v) > 0 && !bytes.Equal(v, []byte("null")) && json.Unmarshal(v, dst) == nil
}

// Legacy is the independent read path. It never consults the mirror.
func Legacy(space string, raw []byte) (View, error) {
	if len(raw) > records.MaxValue {
		return View{}, records.ErrSize
	}
	if !utf8.Valid(raw) {
		return View{}, ErrInvalid
	}
	m, err := object(raw)
	var schema int
	var owner string
	var items []json.RawMessage
	if err != nil || badSurrogate(m["space"]) || !field(m, "schema", &schema) || schema != 1 || !field(m, "space", &owner) || strings.TrimSpace(owner) == "" || !field(m, "items", &items) {
		return View{}, ErrInvalid
	}
	if owner != space {
		return View{}, ErrScope
	}
	v := View{Rows: make([]Row, 0, len(items))}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		obj, e := object(item)
		var r Row
		if e != nil || badSurrogate(obj["key"]) || !field(obj, "key", &r.ID) || !field(obj, "no", &r.Code) || !field(obj, "title", &r.Label) || !field(obj, "note", &r.Detail) || !field(obj, "inactive", &r.Disabled) || strings.TrimSpace(r.ID) == "" || seen[r.ID] || strings.TrimSpace(r.Code) == "" || strings.TrimSpace(r.Label) == "" {
			return View{}, ErrInvalid
		}
		seen[r.ID] = true
		v.Rows = append(v.Rows, r)
	}
	if badSurrogate(m["chosen"]) || json.Unmarshal(m["chosen"], &v.Current) != nil || (v.Current != nil && !seen[*v.Current]) {
		return View{}, ErrInvalid
	}
	return v, nil
}
