package workbench

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"sync"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
)

//go:embed desktop-watch.py
var desktopWatch string

type desktopWatchState struct {
	sync.Mutex
	active bool
	starts uint64
}

func (s *Server) watchDesktopLogins() {
	epoch, unlocked := s.account.access()
	if !unlocked {
		return
	}
	monitor := &s.desktopLoginWatch
	monitor.Lock()
	monitor.starts++
	if monitor.active {
		monitor.Unlock()
		return
	}
	monitor.active = true
	start := monitor.starts
	monitor.Unlock()
	ctx, finish, err := s.beginActivity(epoch)
	if err != nil {
		monitor.Lock()
		monitor.active = false
		monitor.Unlock()
		return
	}
	go func() {
		defer finish()
		defer func() {
			monitor.Lock()
			monitor.active = false
			retry := monitor.starts != start
			monitor.Unlock()
			if retry && ctx.Err() == nil {
				s.watchDesktopLogins()
			}
		}()
		cmd := s.sshCommand(ctx, "-T", s.sshTarget(), "--", "exec /usr/bin/python3 -I -c "+shellescape.Quote(desktopWatch))
		pipe, err := cmd.StdoutPipe()
		if err != nil {
			return
		}
		if err = cmd.Start(); err != nil {
			pipe.Close()
			return
		}
		defer cmd.Wait()
		scanner := bufio.NewScanner(pipe)
		for scanner.Scan() {
			if scanner.Text() != "changed" {
				continue
			}
			s.op.Lock()
			if ctx.Err() == nil {
				check, cancel := context.WithTimeout(ctx, 90*time.Second)
				if seen, err := s.inspectDesktops(check); err == nil {
					s.noteDesktopStop(s.reconcileDesktops(check, seen))
					s.desktopCatalogRevision.Add(1)
				}
				cancel()
			}
			s.op.Unlock()
		}
	}()
}

// The watcher stops a Desktop that signed in to another identity than the
// environment's. Nobody waits for its result, so keep the reason where the
// account panel shows it (login_notice) instead of dropping it.
func (s *Server) noteDesktopStop(err error) {
	if err == nil {
		return
	}
	if !errors.Is(err, errEnvironmentIdentity) && !errors.Is(err, errEnvironmentShared) && !errors.Is(err, errEnvironmentDamaged) {
		diagnostics.Log("warn", "desktop", fmt.Sprintf("desktop login watch: reconcile failed err=%v", err))
		return
	}
	// reconcileDesktops joins the reason with the stop's own error, if any.
	notice := "Desktop 中登录的身份不符合此环境，已停止 Desktop。"
	if joined, ok := err.(interface{ Unwrap() []error }); ok && len(joined.Unwrap()) > 1 {
		notice = "Desktop 中登录的身份不符合此环境，未能停止 Desktop，请关闭 Desktop 后重试。"
	}
	// The refusal's own message, not the bare sentinel: in a pinned
	// environment whose owner's card was deleted it says that the deletion
	// did not release the pin and how the owner gets back in
	// (environmentOwnerRemoved; coordinator ruling 13.1).
	reason := err
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, part := range joined.Unwrap() {
			if errors.Is(part, errEnvironmentIdentity) || errors.Is(part, errEnvironmentShared) || errors.Is(part, errEnvironmentDamaged) {
				reason = part
				break
			}
		}
	}
	notice += reason.Error()
	m := &s.claudeAccounts
	m.mu.Lock()
	m.loginNotice = notice
	m.mu.Unlock()
}
