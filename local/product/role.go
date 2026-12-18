package main

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
)

type roleStatus int

const (
	roleUnknown roleStatus = iota
	roleEmpty
	roleOwner
	roleWork
)

// This is a local directory inspection, not an OS role or network attestation.
func (s session) role() roleStatus {
	if s.validate() != nil {
		return roleUnknown
	}
	a, b := filepath.Join(s.home, vault), filepath.Join(s.home, workspace)
	x, y := platformPlain(a), platformPlain(b)
	switch {
	case errors.Is(x, fs.ErrNotExist) && errors.Is(y, fs.ErrNotExist):
		return roleEmpty
	case x == nil && errors.Is(y, fs.ErrNotExist) && privateDir(a, false) == nil && checkContents(filepath.Join(a, sample), sampleText):
		return roleOwner
	case y == nil && errors.Is(x, fs.ErrNotExist) && privateDir(b, false) == nil:
		return roleWork
	}
	return roleUnknown
}
func (r roleStatus) describe() string {
	switch r {
	case roleOwner:
		return "发现主账户样本。若误选，请保留原目录，改用另一个专用标准账户。"
	case roleWork:
		return "已有工作区。请勿在此建立主账户样本。"
	case roleEmpty:
		return "尚无本机角色标记。日常主账户才选 1，新建的工作账户直接选 3。"
	default:
		return "角色冲突、目录异常或无法核实。请保留原文件，换用明确的专用账户。"
	}
}
func (s session) prepareOwner(ask askUser) error {
	before := s.role()
	fmt.Println(before.describe())
	if before == roleOwner {
		return nil
	} // Existing sample was checked read-only.
	if before != roleEmpty {
		return wrongUser
	}
	fmt.Println("选 1 会把本账户标成主账户。之后不能再把它当工作账户。")
	if s.standard {
		fmt.Println("当前是标准账户。若这是新建的专用账户，请返回选 3。标准主账户可以检查工作区，启用系统账户限制需要本机管理员作为主账户。")
	}
	if ask("确认这里是日常主账户，输入 PRIMARY，其他取消 › ") != "PRIMARY" {
		return errors.New("已取消，未写入样本。")
	}
	if s.role() != before {
		return errors.New("目录状态已变化，请先用 20 复查。")
	}
	return s.prepare()
}
