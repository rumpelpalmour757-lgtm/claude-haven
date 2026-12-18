package workbench

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/vm"
)

// A ticket belongs to one controller process, unlocked session and observed
// VM boot. It is neither persisted nor shared with another account profile.
type accountQueue struct {
	mu     sync.Mutex
	ticket queueTicket
	work   sync.RWMutex
	// In tests, substitute the hypervisor and the live guest observations.
	vmProbe    func(context.Context) (string, error)
	guestProbe func(context.Context) queueResult
}

type queueTicket struct {
	token, session string
	epoch          context.Context
	until          time.Time
	view           queueResult
}

type queueResult struct {
	State                     string `json:"state"`
	Reason                    string `json:"reason,omitempty"`
	Ticket                    string `json:"ticket,omitempty"`
	owner, boot, desktop, job string
}

func queueBusy(reason string) queueResult    { return queueResult{State: "busy", Reason: reason} }
func queueUnknown(reason string) queueResult { return queueResult{State: "unknown", Reason: reason} }

// Count admitted writes (even before a job/terminal is registered) and
// outgoing transfer streams. Locking the workbench must remain possible.
func queueWorkRequest(r *http.Request) bool {
	path := r.URL.Path
	if path == "/api/safety/close" || !strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/api/account-queue/") || isLockedAllowedRoute(r) {
		return false
	}
	return r.Method != http.MethodGet && r.Method != http.MethodHead ||
		strings.HasPrefix(path, "/api/browser/files/downloads/") ||
		strings.HasPrefix(path, "/api/clipboard/files/") || path == "/api/audio/input"
}

// The desktop gateway verifies the calling window before supplying its own
// controller credentials. The workload still requires its own unlocked epoch.
func (s *Server) queueAccess(w http.ResponseWriter, r *http.Request, stop bool) bool {
	if s.desktopEntry || !s.standardAccess(r) || requestInitiator(r) != jobInitiatorDesktop ||
		(stop && !cage.IsAccountEnvironment(s.profile)) {
		http.Error(w, "请在本机独立账号窗口操作，主环境不能自动停止", http.StatusForbidden)
		return false
	}
	if _, ok := s.account.access(); !ok {
		http.Error(w, "请先解锁本机工作台", http.StatusLocked)
		return false
	}
	return true
}

func (s *Server) probeAccountQueue(w http.ResponseWriter, r *http.Request) {
	if !s.queueAccess(w, r, false) || !readJSON(w, r, &struct{}{}, 1024) {
		return
	}
	q := &s.accountQueue
	if !s.op.TryLock() {
		jsonReply(w, queueBusy(handoffBusyOperation))
		return
	}
	defer s.op.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), vmProbeTimeout)
	defer cancel()
	view := s.queueSnapshot(ctx, false)
	q.mu.Lock()
	q.ticket = queueTicket{}
	if (view.State == "idle" || view.State == "review") && cage.IsAccountEnvironment(s.profile) {
		epoch, ok := s.account.access()
		if !ok || ctx.Err() != nil {
			view = queueUnknown("解锁状态已变化，请重新检查")
		} else {
			q.ticket = queueTicket{randomToken(), s.currentSession(), epoch, time.Now().Add(time.Minute), view}
			view.Ticket = q.ticket.token
		}
	}
	q.mu.Unlock()
	jsonReply(w, view)
}

func (s *Server) stopAccountQueue(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Ticket    string `json:"ticket"`
		Confirmed bool   `json:"confirmed"`
	}
	if !s.queueAccess(w, r, true) || !readJSON(w, r, &input, 1024) {
		return
	}
	q := &s.accountQueue
	q.mu.Lock()
	ticket := q.ticket
	if !equalSecret(input.Ticket, ticket.token) {
		q.mu.Unlock()
		jsonReply(w, queueUnknown("停机凭证无效，请重新检查"))
		return
	}
	q.ticket = queueTicket{}
	q.mu.Unlock()
	if ticket.view.State == "review" && !input.Confirmed {
		jsonReply(w, ticket.view)
		return
	}
	if !q.work.TryLock() {
		jsonReply(w, queueBusy("正在执行请求或传输文件"))
		return
	}
	defer q.work.Unlock()
	// The local gateway waits at most 30 seconds for HTTP headers. A healthy
	// shutdown can take longer. Send no result until verification completes.
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = http.NewResponseController(w).Flush()
	jsonReply(w, s.queueStop(r.Context(), ticket))
}

func (s *Server) queueTicketValid(ctx context.Context, ticket queueTicket) bool {
	epoch, ok := s.account.access()
	return ok && epoch == ticket.epoch && ctx.Err() == nil && time.Now().Before(ticket.until) &&
		equalSecret(s.currentSession(), ticket.session)
}

// Keep admission closed through a second, uncached inspection and through
// completion of the normal stop job. Never use the manual stop route, which
// intentionally cancels work and supersedes a running job.
func (s *Server) queueStop(ctx context.Context, ticket queueTicket) queueResult {
	if !s.queueTicketValid(ctx, ticket) {
		return queueUnknown("停机凭证已过期，请重新检查")
	}
	if !s.op.TryLock() {
		return queueBusy(handoffBusyOperation)
	}
	probe, cancel := context.WithTimeout(ctx, vmProbeTimeout)
	view := s.queueSnapshot(probe, true)
	cancel()
	if view != ticket.view || !s.queueTicketValid(ctx, ticket) {
		s.op.Unlock()
		if view.State == "busy" || view.State == "unknown" || view.State == "stopped" {
			return view
		}
		return queueUnknown("虚拟机或任务状态已变化，请重新检查")
	}
	s.mu.Lock()
	if s.closing || !s.ready || s.jobs.snapshot().Running {
		s.mu.Unlock()
		s.op.Unlock()
		return queueBusy(handoffBusyOperation)
	}
	job, err := s.jobs.submitWithInitiator(&s.op, "stop", jobInitiatorDesktop, s.safety.pauseVersion, nil, nil, func() error {
		if !s.queueTicketValid(ctx, ticket) {
			return errors.New("解锁状态已变化，未停止环境")
		}
		_ = s.pauseNetworkNow("正在停止独立账号环境")
		return s.hookStopEnv()
	})
	s.mu.Unlock()
	s.op.Unlock()
	if err != nil {
		return queueUnknown("未能提交停机任务")
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		current := s.jobs.snapshot()
		if current.ID != job.ID || current.Error != "" || current.Canceled {
			return queueUnknown("停机任务发生变化或未成功，未切换账号")
		}
		if !current.Running {
			break
		}
		// An admitted stop outlives a disconnected window. Keep new work
		// out until the job manager confirms it has finished.
		<-ticker.C
	}
	verify, cancelVerify := context.WithTimeout(ctx, vmProbeTimeout)
	defer cancelVerify()
	owner, err := s.queueVM(verify)
	if err != nil || owner != "" || verify.Err() != nil || s.jobs.snapshot().ID != job.ID {
		return queueUnknown(handoffVMUnknown)
	}
	return queueResult{State: "stopped"}
}

func (s *Server) queueSnapshot(ctx context.Context, sealed bool) queueResult {
	if cage.IsAccountEnvironment(s.profile) {
		if s.checkEnvironmentSubject("", false) != nil || cage.ValidateAccountStorage(s.profile) != nil {
			return queueUnknown(errEnvironmentDamaged.Error())
		}
	}
	if reason := s.queueHostBusy(sealed); reason != "" {
		return queueBusy(reason)
	}
	owner, err := s.queueVM(ctx)
	if err != nil || ctx.Err() != nil {
		return queueUnknown(handoffVMUnknown)
	}
	s.mu.Lock()
	ready, update := s.ready, s.guestUpdateRequired || s.guestUpdateError != ""
	s.mu.Unlock()
	if owner == "" && !ready {
		if reason := s.queueHostBusy(sealed); reason != "" {
			return queueBusy(reason)
		}
		return queueResult{State: "stopped"}
	}
	if !cage.IsAccountEnvironment(s.profile) {
		return queueBusy("请先在主窗口手动停止主环境")
	}
	if owner == "" || !ready || update {
		return queueUnknown("虚拟机尚未就绪或组件需要更新，无法确认任务")
	}
	view := s.queueGuest(ctx)
	if ctx.Err() != nil {
		return queueUnknown("虚拟机任务检查超时")
	}
	if reason := s.queueHostBusy(sealed); reason != "" {
		return queueBusy(reason)
	}
	view.owner, view.job = owner, s.jobs.snapshot().ID
	return view
}

func (s *Server) queueHostBusy(sealed bool) string {
	if !sealed {
		if !s.accountQueue.work.TryLock() {
			return "正在执行请求或传输文件"
		}
		s.accountQueue.work.Unlock()
	}
	if s.jobs.snapshot().Running {
		return handoffBusyJob
	}
	if s.terminals.hasLive() {
		return handoffBusyTerminal
	}
	if len(s.mobileCLI.activeAccounts()) != 0 || s.queueMobileBusy() {
		return handoffBusyMobile
	}
	s.desktopAppOps.mu.Lock()
	for _, op := range s.desktopAppOps.ops {
		if op.running {
			s.desktopAppOps.mu.Unlock()
			return "桌面应用正在执行操作"
		}
	}
	s.desktopAppOps.mu.Unlock()
	if s.browserTabOpenActive(time.Now()) {
		return "正在打开浏览器页面"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || len(s.hostCLIUses) != 0 || s.audioInputClients != 0 || s.projectOperationWaiters != 0 {
		return handoffBusyOperation
	}
	return ""
}

func (s *Server) queueMobileBusy() bool {
	p := &s.phones
	p.mu.Lock()
	surfaces := []*phoneSurfaceState{&p.desktop}
	for _, slot := range p.slots {
		surfaces = append(surfaces, &slot.browser)
	}
	p.mu.Unlock()
	for _, surface := range surfaces {
		if !surface.op.TryLock() {
			return true
		}
		active := surface.session != nil && (surface.session.ctx == nil || surface.session.ctx.Err() == nil || len(surface.session.uploads) != 0)
		surface.op.Unlock()
		if active {
			return true
		}
	}
	return false
}

// Missing/stale PID files alone never prove a stopped VM. Query Lima in this
// profile's actual home, including Windows installations with moved storage.
func (s *Server) queueVM(ctx context.Context) (string, error) {
	if probe := s.accountQueue.vmProbe; probe != nil {
		return probe(ctx)
	}
	if _, err := cage.LoadEnvironmentRecord(s.profile); err != nil {
		return "", err
	}
	owners, err := controllerVMOwners(s.profile)
	if err != nil {
		return "", err
	}
	var machines []*vm.Instance
	if dirs, err := os.ReadDir(filepath.Join(s.profile, "state", "lima")); err == nil {
		if err = s.withEnvironmentLima(func(l *vm.Lima) error {
			var inspectErr error
			machines, inspectErr = l.List(ctx)
			return inspectErr
		}); err != nil {
			return "", err
		}
		// Lima.List omits an instance when its YAML disappears during
		// inspection. Do not call an incomplete profile stopped.
		listed := make(map[string]bool, len(machines))
		for _, m := range machines {
			listed[m.Name] = true
		}
		for _, d := range dirs {
			if d.IsDir() && !strings.HasPrefix(d.Name(), "_") && !strings.HasPrefix(d.Name(), ".") && !listed[d.Name()] {
				return "", errors.New(handoffVMUnknown)
			}
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return queueVMOwner(machines, owners, filepath.Base(s.instanceDir()))
}

func queueVMOwner(machines []*vm.Instance, owners []string, expected string) (string, error) {
	live := ""
	unknown := errors.New(handoffVMUnknown)
	for _, m := range machines {
		if m.ConfigErr != nil || m.Orphaned {
			return "", unknown
		}
		switch m.Status {
		case vm.Stopped:
		case vm.Running:
			if live != "" || m.Name != expected {
				return "", unknown
			}
			live = m.Name
		default:
			return "", unknown
		}
	}
	if live == "" && len(owners) == 0 {
		return "", nil
	}
	if live != "" && len(owners) == 1 && strings.HasPrefix(owners[0], live+"/") {
		return owners[0], nil
	}
	return "", unknown
}
