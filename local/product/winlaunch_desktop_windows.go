//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Claude desktop processes observed through WTS. This only reads metadata;
// it never opens another user's files, terminates a process or asks for
// elevation.
func desktopProcesses() ([]desktopProcess, error) {
	if cacheWTSList.Find() != nil {
		return nil, errors.New("找不到本机进程清单接口")
	}
	var list *cacheWTSProcess
	var n uint32
	ok, _, _ := cacheWTSList.Call(0, 0, 1, uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 || list == nil {
		return nil, errors.New("无法枚举本机进程")
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(list)))
	if n == 0 || n > 1<<20 {
		return nil, errors.New("本机进程清单异常")
	}
	out := make([]desktopProcess, 0, n)
	for _, p := range unsafe.Slice(list, n) {
		name := ""
		if p.name != nil {
			name = windows.UTF16PtrToString(p.name)
		}
		if !strings.EqualFold(name, "Claude.exe") {
			continue
		}
		item := desktopProcess{PID: p.pid, Session: p.session}
		if p.sid == nil || !p.sid.IsValid() {
			return nil, errors.New("无法确认现有 Claude 进程的账户")
		}
		item.SID = p.sid.String()
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.pid)
		if err != nil {
			return nil, errors.New("无法读取现有 Claude 进程状态")
		}
		var created, exited, kernel, user windows.Filetime
		if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) == nil {
			item.Created = uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
		}
		buf := make([]uint16, 32768)
		size := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) == nil {
			item.Image = windows.UTF16ToString(buf[:size])
		}
		windows.CloseHandle(h)
		if item.Created == 0 || item.Image == "" {
			return nil, errors.New("部分 Claude 进程状态不完整")
		}
		out = append(out, item)
	}
	return out, nil
}

func filetimeNow() uint64 {
	return uint64(time.Now().UnixNano()/100) + 116444736000000000
}

func waitDesktopLaunch(before []desktopProcess, sid string, session uint32, packageRoot string, started uint64, limit time.Duration) desktopLaunchDecision {
	deadline := time.Now().Add(limit)
	last := desktopLaunchDecision{State: desktopLaunchUnverified, Reason: "尚无进程观测结果"}
	for {
		after, err := desktopProcesses()
		if err != nil {
			last = desktopLaunchDecision{State: desktopLaunchUnverified, Reason: "无法读取启动后的进程状态"}
		} else {
			last = decideDesktopLaunch(before, after, sid, session, packageRoot, started)
			if last.State == desktopLaunchConfirmed || last.State == desktopLaunchRejected {
				return last
			}
		}
		if time.Now().After(deadline) {
			return last
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func desktopLaunchProbe() ([]desktopProcess, uint64, uint32, error) {
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil || session == 0 {
		return nil, 0, 0, errors.New("无法确认当前登录会话，未启动。")
	}
	before, err := desktopProcesses()
	if err != nil {
		return nil, 0, 0, errors.New("无法记录启动前进程状态，未启动。")
	}
	return before, filetimeNow(), session, nil
}

func verifyDesktopLaunchAfterRequest(before []desktopProcess, sid string, session uint32, packageRoot string, started uint64) {
	reportDesktopLaunch(waitDesktopLaunch(before, sid, session, packageRoot, started, 10*time.Second))
}

func reportDesktopLaunch(d desktopLaunchDecision) {
	switch d.State {
	case desktopLaunchConfirmed:
		fmt.Printf("已发请求 · 已核实本次新进程 %d（账户、会话、包路径与创建时间一致）。窗口与网络仍需另行验收。\n", d.PID)
	case desktopLaunchRejected:
		if d.PID != 0 {
			fmt.Printf("已发请求 · 明确未能确认成功：%s（进程 %d）。未终止任何进程。\n", d.Reason, d.PID)
		} else {
			fmt.Printf("已发请求 · 明确未能确认成功：%s。未终止任何进程。\n", d.Reason)
		}
	default:
		fmt.Printf("已发请求 · 无法核实：%s。请从任务管理器核对账户与进程，不要把它当成已验证。\n", d.Reason)
	}
}
