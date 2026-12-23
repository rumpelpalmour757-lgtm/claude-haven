// Package userblock manages one private Windows WFP sublayer per approved SID.
// Only the policy planner is portable. No network controls run on other OSes.
package userblock

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	count          = 5 // sublayer first, then four distinct ALE layers
	complete uint8 = 1<<count - 1
)

var (
	errSID      = errors.New("无法确认目标为独立本地用户，未更改策略。")
	errConflict = errors.New("发现不属于本版的同名 WFP 对象或规则内容不符，已停止。")
	errPartial  = errors.New("此账户的 Haven 规则不完整。请先核实原 SID，选 3 或 4 撤回。")
)

func validSID(sid string) bool {
	if len(sid) > 52 || !strings.HasPrefix(sid, "S-1-5-21-") {
		return false
	}
	parts := strings.Split(sid[len("S-1-5-21-"):], "-")
	if len(parts) != 4 {
		return false
	}
	for i, p := range parts {
		n, e := strconv.ParseUint(p, 10, 32)
		if e != nil || strconv.FormatUint(n, 10) != p || (i == 3 && (n < 1000 || n == 4294967295)) {
			return false
		}
	}
	return true
}

func identifier(sid string, i int) [32]byte {
	return sha256.Sum256([]byte(fmt.Sprintf("HavenLocal-WFP/offline/v1/%d/%s", i, sid)))
}

// All object reads and mutations within one transaction use the same handle.
// inspect returns bits ONLY for objects that matched every field in the plan.
// Any foreign object at a planned key is an error, never treated as absent.
type transactions interface {
	begin(readOnly bool) error
	inspect() (uint8, error)
	change(index int, block bool) error
	commit() error
	abort()
}

func execute(tx transactions, readOnly, block bool) (uint8, error) {
	if e := tx.begin(readOnly); e != nil {
		return 0, e
	}
	done := false
	defer func() {
		if !done {
			tx.abort()
		}
	}()
	mask, e := tx.inspect()
	if e != nil {
		return 0, e
	}
	if mask & ^complete != 0 {
		return 0, errConflict
	}
	if !readOnly {
		want := uint8(0)
		if block {
			want = complete
		}
		if mask != want {
			for n := 0; n < count; n++ {
				i := n
				if !block {
					i = count - 1 - n
				}
				if (mask&(1<<i) != 0) != block {
					if e = tx.change(i, block); e != nil {
						return 0, e
					}
				}
			}
			mask, e = tx.inspect()
			if e != nil {
				return 0, e
			}
			if mask != want {
				return 0, errPartial
			}
		}
	}
	if e = tx.commit(); e != nil {
		return 0, e
	}
	done = true
	return mask, nil
}

func observe(tx transactions) (bool, error) {
	mask, e := execute(tx, true, false)
	if e != nil {
		return false, e
	}
	if mask != 0 && mask != complete {
		return false, incomplete(mask)
	}
	return mask == complete, nil
}

func apply(tx transactions, blocked bool) error {
	if _, e := execute(tx, false, blocked); e != nil {
		return e
	}
	got, e := observe(tx)
	if e != nil {
		return fmt.Errorf("变更已提交，随后无法读回，状态待核实。%w", e)
	}
	if got != blocked {
		return errors.New("提交后规则已变化，请重新检查，不能确认当前网络状态。")
	}
	return nil
}

var objectNames = [count]string{"专用子层", "出站 IPv4 规则", "出站 IPv6 规则", "入站 IPv4 规则", "入站 IPv6 规则"}

func incomplete(mask uint8) error {
	if mask & ^complete != 0 {
		return errConflict
	}
	var missing []string
	for i, name := range objectNames {
		if mask&(1<<i) == 0 {
			missing = append(missing, name)
		}
	}
	if mask == 1 {
		return fmt.Errorf("%w 仅余专用子层，没有核实到四条规则。", errPartial)
	}
	return fmt.Errorf("%w 缺少%s。", errPartial, strings.Join(missing, "、"))
}

// Partial is true only for an incomplete, otherwise fully verified set
// reported by Status. It never grants authorization to modify anything.
func Partial(e error) bool { return errors.Is(e, errPartial) && !errors.Is(e, errConflict) }
