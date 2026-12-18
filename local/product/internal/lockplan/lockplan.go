// Package lockplan coordinates one explicit, reversible per-account deny policy.
// No network route or default policy is ever used as a fallback.
package lockplan

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Pair struct{ Admin, Work, Label string }
type Control struct {
	Read     func() (string, error)
	Record   func(string) error
	Forget   func(string) error
	Current  func() (Pair, error)
	Status   func(string) (bool, error)
	Set      func(string, bool) error
	Loopback func() uint8
}

var (
	ErrTarget   = errors.New("不能唯一确认独立工作账户，或目标与主账户重合。停止新增规则。")
	ErrReceipt  = errors.New("无法确认恢复登记或写盘结果。请保留原 SID，先选 2 核对，再按实际状态撤回。")
	ErrBefore   = errors.New("本进程回环自检未通过，已停止。")
	ErrAfter    = errors.New("规则、账户或本进程回环自检异常。已核对撤回，请分别复查两账户的联网情况。")
	ErrRecovery = errors.New("没有确认撤回成功。请立即使用管理程序查看状态并重试撤回。")
	ErrConfirm  = errors.New("工作账户核对码不匹配，已取消。")
)

// Restrict to canonical local-SAM-style individual SID strings. Locality and
// membership are checked separately by the admin's native workAccount().
func ValidSID(s string) bool { return validAccountSID(s, false) }

// Built-in Administrator (RID 500) may operate the manager, but is never
// a valid work target or recovery receipt. Keep the original receipt format.
func validAccountSID(s string, allowBuiltinAdmin bool) bool {
	if len(s) > maxReceiptSID {
		return false
	}
	parts := strings.Split(s, "-")
	if len(parts) != 8 || strings.Join(parts[:4], "-") != "S-1-5-21" {
		return false
	}
	for i, p := range parts[4:] {
		v, e := strconv.ParseUint(p, 10, 32)
		if e != nil || strconv.FormatUint(v, 10) != p || i == 3 && ((v < 1000 && !(allowBuiltinAdmin && v == 500)) || v == 4294967295) {
			return false
		}
	}
	return true
}

func Code(s string) string {
	if !ValidSID(s) {
		return ""
	}
	d := sha256.Sum256([]byte("Haven Local / work profile / v1 / " + s))
	return fmt.Sprintf("%X-%X", d[:3], d[3:6])
}

func (p Pair) Eligible() bool {
	if !validAccountSID(p.Admin, true) || !ValidSID(p.Work) || p.Admin == p.Work ||
		p.Admin[:strings.LastIndexByte(p.Admin, '-')] != p.Work[:strings.LastIndexByte(p.Work, '-')] {
		return false
	}
	return p.Label != "" && utf8.ValidString(p.Label) && strings.TrimSpace(p.Label) == p.Label &&
		strings.IndexFunc(p.Label, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}

func (c Control) Apply(shown Pair, input string) error {
	if c.Forget == nil {
		return ErrReceipt
	}
	if !shown.Eligible() {
		return ErrTarget
	}
	if input != "LOCK "+Code(shown.Work) {
		return ErrConfirm
	}
	old, e := c.Read()
	if e != nil || old != "" {
		return ErrReceipt
	}
	on, e := c.Status(shown.Work)
	if e != nil {
		return fmt.Errorf("%w 启用前核对规则失败。%w", ErrReceipt, e)
	} else if on {
		return fmt.Errorf("%w 有规则无登记，请先选 4 核对原 SID。", ErrReceipt)
	}
	before := c.Loopback()
	if before&1 == 0 {
		return ErrBefore
	}
	actual, e := c.Current()
	if e != nil || !actual.Eligible() || shown != actual {
		return ErrTarget
	}
	if e = c.Record(actual.Work); e != nil {
		return fmt.Errorf("未写入新规则。%w", e)
	}
	// Durable recovery reference exists before any filter can be created.
	if recorded, e := c.Read(); e != nil || recorded != actual.Work {
		return ErrReceipt
	}
	// A registry flush can block long enough for a role, session or policy
	// change. Revalidate before the first policy write, not only afterward.
	// On failure, only a verified receipt with no matching objects is eligible
	// for cleanup. Never call Remove here; no rule has been created by this call.
	if active, err := c.Status(actual.Work); err != nil {
		return fmt.Errorf("%w 写盘后规则无法核实，保留登记。%w", ErrReceipt, err)
	} else if active {
		return fmt.Errorf("%w 写盘期间发现已有规则，未新增或撤回。", ErrReceipt)
	}
	if latest, err := c.Current(); err != nil || latest != actual {
		if clearErr := c.ClearVerified(actual.Work); clearErr != nil {
			return fmt.Errorf("%w %w %w", ErrTarget, ErrRecovery, clearErr)
		}
		return ErrTarget
	}
	if recorded, err := c.Read(); err != nil || recorded != actual.Work {
		return ErrReceipt
	}
	if err := c.Set(actual.Work, true); err != nil {
		// Failed verification after a successful commit is possible. Undo ONLY
		// this target's validated objects. Never flush a sublayer or host policy.
		active, q := c.Status(actual.Work)
		if q == nil && !active {
			if clearErr := c.ClearVerified(actual.Work); clearErr != nil {
				return fmt.Errorf("%w %w", ErrRecovery, clearErr)
			}
			return fmt.Errorf("本次未启用。%w", err)
		}
		if rollbackErr := c.Remove(actual.Work); rollbackErr != nil {
			return fmt.Errorf("%w %w", ErrRecovery, rollbackErr)
		}
		return ErrAfter
	}
	active, e := c.Status(actual.Work)
	after := c.Loopback()
	pair, e2 := c.Current()
	recorded, e3 := c.Read()
	if e != nil || !active || e2 != nil || pair != actual || after&before != before || e3 != nil || recorded != actual.Work {
		if rollbackErr := c.Remove(actual.Work); rollbackErr != nil {
			return fmt.Errorf("%w %w", ErrRecovery, rollbackErr)
		}
		return ErrAfter
	}
	return nil
}

// Removing a deny is allowed after account rename, deletion, or promotion.
// Removal always checks the exact receipt, independent of current profile markers.
func (c Control) Remove(sid string) error {
	current, e := c.Read()
	if c.Forget == nil || e != nil || !ValidSID(sid) || sid != current {
		return ErrReceipt
	}
	if e = c.Set(sid, false); e != nil {
		return fmt.Errorf("%w %w", ErrRecovery, e)
	}
	return c.ClearVerified(sid)
}
