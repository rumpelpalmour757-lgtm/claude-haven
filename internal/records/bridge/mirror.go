package bridge

import (
	"bytes"
	"errors"

	"github.com/Lee-xeo/Claude-Cage/internal/records"
)

// Mirror copies original bytes without writing to the source. A zero
// expected version permits creation or a replay of identical bytes.
func Mirror(db Store, space string, old []byte, expected uint64) (uint64, error) {
	if _, e := Legacy(space, old); e != nil {
		return 0, e
	}
	read := func() (records.Record, error) {
		r, e := db.Read(Key)
		if e == nil {
			_, e = Legacy(space, r.Value)
		}
		return r, e
	}
	r, e := read()
	if expected == 0 && errors.Is(e, records.ErrMissing) {
		created, ce := db.Create(Key, old)
		if ce == nil {
			return created.Version, nil
		}
		if !errors.Is(ce, records.ErrExists) {
			return 0, ce
		}
		r, e = read()
	}
	if e != nil {
		return 0, e
	}
	if expected <= r.Version && bytes.Equal(old, r.Value) {
		return r.Version, nil
	}
	if expected != r.Version {
		return 0, records.ErrConflict
	}
	next, e := db.Update(Key, expected, func(now []byte) ([]byte, error) {
		if !bytes.Equal(now, r.Value) {
			return nil, records.ErrConflict
		}
		return old, nil
	})
	if errors.Is(e, records.ErrConflict) {
		after, re := read()
		if re != nil {
			return 0, re
		}
		if bytes.Equal(old, after.Value) {
			return after.Version, nil
		}
	}
	if e != nil {
		return 0, e
	}
	return next.Version, nil
}

// Preview validates the stored scope. It never falls back to the source.
func Preview(db Store, space string) (View, uint64, error) {
	r, err := db.Read(Key)
	if err != nil {
		return View{}, 0, err
	}
	v, err := Legacy(space, r.Value)
	if err != nil {
		return View{}, 0, err
	}
	return v, r.Version, nil
}
