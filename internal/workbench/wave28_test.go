package workbench

import (
	"context"
	"testing"
	"time"
)

func TestWave28ProfileLaneCapAndCancel(t *testing.T) {
	m := &browserProfileManager{}
	unlock, err := m.lockLane(context.Background(), "a1b2c3d4e5f6a1b2c3d4e5f6")
	if err != nil {
		t.Fatal(err)
	}
	// Queued waiters leave on ctx cancel instead of piling up unbounded.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := m.lockLane(ctx, "a1b2c3d4e5f6a1b2c3d4e5f6")
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled waiter acquired lane")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled waiter did not leave queue")
	}
	// Other profiles are not blocked by this lane (no stripe collisions).
	other, err := m.lockLane(context.Background(), "11223344556677889900aabb")
	if err != nil {
		t.Fatal(err)
	}
	other()
	unlock()
	if len(m.lanes) != 0 {
		t.Fatalf("lanes leaked: %d", len(m.lanes))
	}
}
