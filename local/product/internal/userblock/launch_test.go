package userblock

import (
	"errors"
	"testing"
)

func TestLaunchNeedsTwoEmptyReads(t *testing.T) {
	denied := errors.New("read denied")
	for _, tc := range []struct {
		name          string
		first, second uint8
		errorAt       int
		wantErr       error
		blocked       bool
		calls         int
	}{
		{name: "clean", calls: 2},
		{name: "active", first: complete, blocked: true, calls: 1},
		{name: "new block", second: complete, blocked: true, calls: 2},
		{name: "partial", first: 1, wantErr: errPartial, calls: 1},
		{name: "new orphan", second: 4, wantErr: errPartial, calls: 2},
		{name: "foreign", second: 128, wantErr: errConflict, calls: 2},
		{name: "permission", errorAt: 1, wantErr: denied, calls: 1},
		{name: "read lost", errorAt: 2, wantErr: denied, calls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			active, err := checkLaunchKeys(func() (uint8, error) {
				calls++
				if calls == tc.errorAt {
					return 0, denied
				}
				return []uint8{tc.first, tc.second}[calls-1], nil
			})
			if calls != tc.calls || !errors.Is(err, tc.wantErr) || active != tc.blocked {
				t.Fatalf("reads=%d active=%v err=%v", calls, active, err)
			}
		})
	}
}
