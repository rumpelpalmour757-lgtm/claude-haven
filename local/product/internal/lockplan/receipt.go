package lockplan

import "fmt"

// A REG_SZ SID is ASCII encoded as UTF-16LE with one terminating NUL.
// Bound the raw read and reject embedded NULs, trailing data or truncation.
const maxReceiptSID = 68

func decodePointer(raw []byte) (string, error) {
	n := len(raw)
	if n < 4 || n%2 != 0 || n > 2*(maxReceiptSID+1) || raw[n-1] != 0 || raw[n-2] != 0 {
		return "", ErrReceipt
	}
	var ascii [maxReceiptSID]byte
	for i := 0; i < n-2; i += 2 {
		if raw[i+1] != 0 || raw[i] == 0 || raw[i] > 127 {
			return "", ErrReceipt
		}
		ascii[i/2] = raw[i]
	}
	sid := string(ascii[:n/2-1])
	if !ValidSID(sid) {
		return "", ErrReceipt
	}
	return sid, nil
}

// Never compensate an uncertain flush by erasing the recovery pointer.
// Read back on the original handle before returning to the outer controller.
func persistPointer(old, next string, read func() (string, error), mutate, flush func() error) error {
	if (old == "") == (next == "") || old != "" && !ValidSID(old) || next != "" && !ValidSID(next) {
		return ErrReceipt
	}
	if have, e := read(); e != nil {
		return fmt.Errorf("%w 写入前读取登记失败。", ErrReceipt)
	} else if have != old {
		return fmt.Errorf("%w 原登记与预期不同，未覆盖。", ErrReceipt)
	}
	if mutate() != nil {
		return fmt.Errorf("%w 注册表写入或删除失败。", ErrReceipt)
	}
	if flush() != nil {
		return fmt.Errorf("%w 无法确认登记已持久保存，重启后请再次核对。", ErrReceipt)
	}
	if have, e := read(); e != nil || have != next {
		return fmt.Errorf("%w 登记写盘后回读不符。", ErrReceipt)
	}
	return nil
}

// ClearVerified is used by normal rollback and by the explicitly confirmed
// emergency path. Both operations run under the same manager lock. The
// registry and WFP have no shared transaction, so check both again even
// when the registry writer reports an uncertain result. Never recreate a
// pointer on a race, or claim an incomplete recovery has succeeded.
func (c Control) ClearVerified(expected string) error {
	if !ValidSID(expected) || c.Read == nil || c.Status == nil || c.Forget == nil {
		return ErrReceipt
	}
	if recorded, e := c.Read(); e != nil || recorded != expected {
		return fmt.Errorf("%w 清理前原登记不符或无法读取，未删除登记。", ErrReceipt)
	}
	if on, e := c.Status(expected); e != nil {
		return fmt.Errorf("%w 清理前核对失败，未删除登记。%w", ErrRecovery, e)
	} else if on {
		return fmt.Errorf("%w 仍有规则，未删除登记。", ErrRecovery)
	}
	if recorded, e := c.Read(); e != nil || recorded != expected {
		return fmt.Errorf("%w 核对期间登记变化或读取失败，未删除登记。", ErrReceipt)
	}
	forgetErr := c.Forget(expected)
	first, readErr := c.Read()
	on, policyErr := c.Status(expected)
	last, lastErr := c.Read()
	if readErr != nil || lastErr != nil || first != last {
		return fmt.Errorf("%w 清理后登记读取失败或发生变化。请先选 2 核对。", ErrReceipt)
	}
	if first != "" && first != expected {
		return fmt.Errorf("%w 清理后发现不同的目标登记，未继续操作。", ErrReceipt)
	}
	if policyErr != nil {
		return fmt.Errorf("%w 完成登记操作后未能核对规则。请保留原 SID。%w", ErrRecovery, policyErr)
	}
	if on {
		if first == "" {
			return fmt.Errorf("%w 有规则无登记。请用选项 4 核对原 SID。", ErrRecovery)
		}
		return fmt.Errorf("%w 仍有登记和规则。请先选 2 核对。", ErrRecovery)
	}
	if first != "" {
		return fmt.Errorf("%w 有登记无规则。请先选 2 核对，再用 3 清理原登记。", ErrReceipt)
	}
	if forgetErr != nil {
		return fmt.Errorf("%w 当前未见登记和规则，写盘结果仍需在重启后核对。%w", ErrReceipt, forgetErr)
	}
	return nil
}
