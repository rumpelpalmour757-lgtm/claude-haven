package main

import (
	"os"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func syscallN(fn uintptr, args ...uintptr) (uintptr, uintptr, syscall.Errno) {
	return syscall.SyscallN(fn, args...)
}

// runTestWindow shows one plain native window with a text box and writes what
// arrives in it to out. It exists to test the Windows mechanism without Claude.
func runTestWindow(out string, life time.Duration) error {
	str := func(s string) uintptr { p, _ := windows.UTF16PtrFromString(s); return uintptr(unsafe.Pointer(p)) }
	create := user32.NewProc("CreateWindowExW")
	const visible, overlapped, child, multiline, border = 0x10000000, 0x00CF0000, 0x40000000, 0x4, 0x00800000
	top, _, err := create.Call(0, str("STATIC"), str("Haven lab test window"), visible|overlapped, 120, 120, 640, 420, 0, 0, 0, 0)
	if top == 0 {
		return err
	}
	edit, _, err := create.Call(0, str("EDIT"), 0, visible|child|multiline|border, 10, 10, 600, 340, top, 0, 0, 0)
	if edit == 0 {
		return err
	}
	setFocus, peek := user32.NewProc("SetFocus"), user32.NewProc("PeekMessageW")
	translate, dispatch, getText := user32.NewProc("TranslateMessage"), user32.NewProc("DispatchMessageW"), user32.NewProc("GetWindowTextW")
	setFocus.Call(edit)
	var msg [12]uintptr
	last, lastFront := "", uintptr(0)
	for end := time.Now().Add(life); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		for {
			r, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
			if r == 0 {
				break
			}
			translate.Call(uintptr(unsafe.Pointer(&msg)))
			dispatch.Call(uintptr(unsafe.Pointer(&msg)))
		}
		if h, _, _ := getForegroundWindow.Call(); h != lastFront {
			if lastFront = h; h == top {
				setFocus.Call(edit)
			}
		}
		buf := make([]uint16, 512)
		getText.Call(edit, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if s := windows.UTF16ToString(buf); s != last {
			last = s
			if err := os.WriteFile(out, []byte(s), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
