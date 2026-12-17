package workbench

import (
	"context"
	"testing"
	"time"
)

func TestWave29NormalizeRegionValidatesAutoLocale(t *testing.T) {
	// Invalid auto values are cleared, not stored verbatim (and load
	// validation must not brick existing dirty stores).
	if _, locale, lang, err := normalizeProfileRegion(true, true, "", "zh_CN.GB18030", "not a lang"); err != nil || locale != "" || lang != "" {
		t.Fatalf("auto invalid region = locale %q lang %q err %v, want cleared", locale, lang, err)
	}
}

func TestWave29LaneUnlockIdempotentAndCap(t *testing.T) {
	m := &browserProfileManager{}
	id := "a1b2c3d4e5f6a1b2c3d4e5f6"
	unlock, err := m.lockLane(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	unlock() // second call must not block or release another holder
	again, err := m.lockLane(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer again()
	// Fill pending to cap: holder + 15 waiters, 17th is busy.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i := 0; i < 15; i++ {
		go func() { _, _ = m.lockLane(ctx, id) }()
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		m.laneMu.Lock()
		pending := 0
		if lane := m.lanes[id]; lane != nil {
			pending = lane.pending
		}
		m.laneMu.Unlock()
		if pending >= 16 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := m.lockLane(context.Background(), id); err != errProfileLaneBusy {
		t.Fatalf("17th lane err = %v, want busy", err)
	}
}
