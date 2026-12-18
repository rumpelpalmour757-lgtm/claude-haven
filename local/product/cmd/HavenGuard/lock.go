package main

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

var (
	errLockBusy   = errors.New("管理锁正在使用或状态刚发生变化。请等待原窗口结束操作，再重试。")
	errLockUnsafe = errors.New("无法安全获取管理锁，已停止。")
	// Only the race between CREATE_NEW's name collision and OPEN_EXISTING
	// may produce this sentinel. It never covers an access or path error.
	errLockGone = errors.New("原锁恰在重新打开前消失。")
)

// A local diagnostic only. Never echo a control character in the terminal.
// The path is a reference for an administrator, not a command to execute.
func lockProblem(kind error, path, reason string) error {
	if path == "" || strings.IndexFunc(path, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) >= 0 {
		path = "无法安全显示，请管理员核对系统的 Program Files 位置"
	}
	return fmt.Errorf("%w %s\n管理锁位置（仅本机核对）  %s", kind, reason, path)
}

// Every attempt, including the single retry, must validate the directory
// chain and acquire its own exclusive handle. Never proceed on a lock error.
func acquireLock(attempt func() (func(), bool, error)) (func(), bool, error) {
	for i := 0; i < 2; i++ {
		release, existing, err := attempt()
		if err == nil && release != nil {
			return release, existing, nil
		}
		if release != nil {
			release()
			return nil, false, errLockUnsafe
		}
		if err == nil {
			return nil, false, errLockUnsafe
		}
		if !errors.Is(err, errLockGone) {
			return nil, false, err
		}
		if i == 1 {
			return nil, false, fmt.Errorf("%w 已复查一次。%v", errLockBusy, err)
		}
	}
	return nil, false, errLockUnsafe
}
