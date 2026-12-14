package records

import (
	"errors"
	"runtime"
	"sync/atomic"
)

// ErrClosed reports a call on a Store after Close.
var ErrClosed = errors.New("store is closed")

// opening is one call of Open. Copies of a Store share it, so closing one
// copy closes them all; Stores from separate Open calls are independent.
// It holds one reference to the directory's handle (see pinDir) and gives
// it back once it is closed and no call is running. A Store that is never
// closed gives it back when it is garbage collected, as before Close existed.
type opening struct {
	state   atomic.Int64 // number of running calls, plus closedBit once closed
	pin     *pin
	cleanup runtime.Cleanup
}

const closedBit = 1 << 62

func newOpening(p *pin) *opening {
	o := &opening{pin: p}
	o.cleanup = runtime.AddCleanup(o, releasePin, p)
	return o
}

// enter registers a running call. It refuses once the Store is closed.
// A Store without an opening (the zero Store) is left to openDir to refuse.
func (o *opening) enter() error {
	if o == nil {
		return nil
	}
	for {
		v := o.state.Load()
		if v&closedBit != 0 {
			return ErrClosed
		}
		if o.state.CompareAndSwap(v, v+1) {
			return nil
		}
	}
}

func (o *opening) leave() {
	if o != nil && o.state.Add(-1) == closedBit {
		o.release()
	}
}

// release runs exactly once: from Close when nothing is running, or from
// the last running call that ends after Close.
func (o *opening) release() {
	o.cleanup.Stop()
	releasePin(o.pin)
}

// Close releases this Store's hold on its directory. Calls already running
// finish normally, and the hold is given back when the last of them ends;
// Close does not wait for them, so a write that started earlier may still be
// in progress when Close returns. Wait for those calls to return before
// removing or replacing the directory. Later Create, Read and Update calls
// return ErrClosed; their argument checks run first, so an invalid name, an
// oversized value or a nil edit function still reports ErrName, ErrSize or
// ErrEdit, and nothing is written either way. Copies of this Store are closed
// with it; a Store from another Open of the same directory is not affected.
// Closing again returns nil. A Store that is never closed releases its hold
// when it is garbage collected.
func (s Store) Close() error {
	o := s.open
	if o == nil {
		return nil
	}
	for {
		v := o.state.Load()
		if v&closedBit != 0 {
			return nil
		}
		if o.state.CompareAndSwap(v, v|closedBit) {
			if v == 0 {
				o.release()
			}
			return nil
		}
	}
}
