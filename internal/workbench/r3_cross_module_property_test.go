package workbench

// Round 3, #7 follow-up: one random-order property test across modules.
//
// Two independent account environments on one PC (profiles a and b, the same
// HOME and the same workspace) each hold exactly one pinned account, as this
// version allows. Random steps mix logins (the environment's own account, the
// other environment's account, an intruder, signed out), lock and unlock,
// network reconnects, a conversation moving to a new terminal, account
// switching and new tasks, browser-environment and account exit changes,
// ending and reopening tasks, deleting the account and adding it back, and
// login checks that answer late.
//
// After every step the test reads the UI view, the account binding of every
// conversation and which account every terminal and new task runs on, and
// checks that the three agree and that nothing of the other environment
// changed. A finding that one environment shows, binds or runs another
// identity ("串账户") stops the run at once.
//
// Only fictitious identities and temporary directories are used. The official
// CLI status probe is scripted and nothing signs in anywhere. This simulates
// the host-side state only; it says nothing about the guest VM or real devices.
//
// P0-1 R3-7-NOID (2026-12-16) added two finding classes, 新任务未带本人身份
// 校验启动 (unchecked-launch) and 本人新任务被拒绝 (false-refuse); see their
// definitions. Steps, weights and the random sequence are unchanged.
//
// Environment:
//   HAVEN_R3_X_SEED     first seed (default 20261800)
//   HAVEN_R3_X_RUNS     seeds (default 1000)
//   HAVEN_R3_X_STEPS    steps per seed (default 40)
//   HAVEN_R3_X_DIR      directory for samples (JSON, one per finding class and seed,
//                       first 5 seeds per class) and <class>-seeds.txt with every
//                       failing seed of the class
//   HAVEN_R3_X_VERSION  commit under test, copied into samples
//   HAVEN_R3_X_ONLY     run only this seed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
	"github.com/google/uuid"
)

var (
	xIdentA = observedAccount("x-owner-a@example.invalid")
	xIdentB = observedAccount("x-owner-b@example.invalid")
	xIdentC = observedAccount("x-intruder-c@example.invalid")
)

// Finding classes. Only xCross stops the run.
const (
	xCross        = "串账户"
	xMissedBlock  = "真实冲突未拦下"
	xFalseStop    = "本人登录被误停"
	xStale        = "旧检查结果覆盖新状态"
	xStatusWrong  = "界面误显示需重新登录"
	xInconsistent = "界面、绑定、任务归属不一致"
	xNoIdentity   = "新任务未校验身份就启动"
	xNote         = "记录（不判失败）"
	// Added for P0-1 R3-7-NOID (2026-12-16). Neither changes the steps or the
	// random sequence, so seeds replay as before; they only add findings.
	//
	// xUnchecked: a new task starts without the owner's subject for the
	// guest-side check in any case xNoIdentity does not cover (the login
	// directory signed out, the default-login check failed, or an account
	// selected without its subject) - requirement 3.
	xUnchecked = "新任务未带本人身份校验启动"
	// xFalseRefuse: the owner's own account is listed, joined and ready and
	// the login directory holds the owner, yet the new task is refused - the
	// allow path of requirements 4 and 5.
	xFalseRefuse = "本人新任务被拒绝"
)

type xFinding struct {
	Class  string `json:"class"`
	Step   int    `json:"step"`
	Env    string `json:"env"`
	Detail string `json:"detail"`
}

type xWorld struct {
	t        *testing.T
	seed     int64
	rng      *rand.Rand
	ctx      context.Context
	project  string
	envs     [2]*xEnv
	step     int
	trace    []string
	findings []xFinding
	slows    []*xSlow
	who      map[string]string
}

type xEnv struct {
	w        *xWorld
	name     string
	s        *Server
	own      claudeGuestSnapshot
	ownIDs   map[string]bool
	probe    *r3Probe
	pin      []byte
	node     string
	browser  string
	truth    claudeGuestSnapshot
	stamp    int
	hint     codeLoginHint
	loginTab *terminalSession
	locked   bool
	tasks    []*xTask
	orphans  []*terminalSession
	tabs     int
}

type xTask struct {
	id    string
	tab   *terminalSession
	state *codeLoginObservation
}

type xSlow struct {
	env      *xEnv
	task     *xTask
	tab      *terminalSession
	h        *r3HeldProbe
	done     chan bool
	owner    bool
	reading  claudeGuestSnapshot
	stamp    int
	finished bool
}

func (w *xWorld) logf(format string, args ...any) {
	w.trace = append(w.trace, fmt.Sprintf("%02d ", w.step)+fmt.Sprintf(format, args...))
}

func (w *xWorld) find(class string, e *xEnv, format string, args ...any) {
	name := ""
	if e != nil {
		name = e.name
	}
	f := xFinding{Class: class, Step: w.step, Env: name, Detail: fmt.Sprintf(format, args...)}
	w.findings = append(w.findings, f)
	w.trace = append(w.trace, fmt.Sprintf("%02d !! [%s] %s: %s", w.step, class, name, f.Detail))
}

func (w *xWorld) crossed() bool {
	for _, f := range w.findings {
		if f.Class == xCross {
			return true
		}
	}
	return false
}

func (w *xWorld) whoIs(subject string) string {
	if subject == "" {
		return "无"
	}
	if n, ok := w.who[subject]; ok {
		return n
	}
	return "未知身份"
}

func (e *xEnv) other() *xEnv {
	if e == e.w.envs[0] {
		return e.w.envs[1]
	}
	return e.w.envs[0]
}

// ---- fixture -------------------------------------------------------------

// A terminal whose PTY ends when it is stopped, so the account list sees it
// as open until then, as it does for a real session.
func (e *xEnv) newTab(shared, connection, account string) *terminalSession {
	e.tabs++
	tab := newTerminalSession(nil)
	tab.id = fmt.Sprintf("x-%s-terminal-%d", e.name, e.tabs)
	tab.kind, tab.workspace = "claude", e.w.project
	tab.sharedID, tab.connectionID, tab.claudeAccountID = shared, connection, account
	tab.claudeAccountSource = "default"
	tab.physicalProfile = "default"
	go func() {
		<-tab.stopping
		close(tab.done)
	}()
	e.s.terminals.mu.Lock()
	if e.s.terminals.sessions == nil {
		e.s.terminals.sessions = map[string]*terminalSession{}
	}
	e.s.terminals.sessions[tab.id] = tab
	e.s.terminals.mu.Unlock()
	return tab
}

func xLive(tab *terminalSession) bool {
	tab.mu.Lock()
	defer tab.mu.Unlock()
	if tab.closed {
		return false
	}
	select {
	case <-tab.done:
		return false
	default:
		return true
	}
}

func xTabView(tab *terminalSession) (connection, account, notice, shared string, live bool) {
	live = xLive(tab)
	tab.mu.Lock()
	defer tab.mu.Unlock()
	return tab.connectionID, tab.claudeAccountID, tab.loginNotice, tab.sharedID, live
}

func (e *xEnv) record(id string) *mobileRecord {
	e.w.t.Helper()
	e.s.mobileCLI.mu.Lock()
	defer e.s.mobileCLI.mu.Unlock()
	record, err := e.s.mobileCLI.record(e.s.profile, id)
	if err != nil {
		e.w.t.Fatal(err)
	}
	snapshot := *record
	return &snapshot
}

func (e *xEnv) writeRecord(record *mobileRecord) {
	e.w.t.Helper()
	e.s.mobileCLI.mu.Lock()
	defer e.s.mobileCLI.mu.Unlock()
	record.changed()
	if err := writePrivate(mobileRecordPath(e.s.profile, record.ID), record); err != nil {
		e.w.t.Fatal(err)
	}
	if e.s.mobileCLI.catalog != nil {
		e.s.mobileCLI.catalog[record.ID] = record.summary()
	}
}

func (e *xEnv) accounts() claudeAccountList {
	e.w.t.Helper()
	e.s.claudeAccounts.mu.Lock()
	defer e.s.claudeAccounts.mu.Unlock()
	list, err := e.s.loadClaudeAccounts()
	if err != nil {
		e.w.t.Fatal(err)
	}
	return list
}

func (e *xEnv) ownAccount() *claudeAccount {
	list := e.accounts()
	for i := range list.Accounts {
		if list.Accounts[i].subject() == e.own.subject() {
			a := list.Accounts[i]
			return &a
		}
	}
	return nil
}

// A conversation launched on sel, in a new terminal, as cli_channel does.
func (e *xEnv) launch(sel claudeSelection) *xTask {
	id := uuid.NewString()
	if _, err := e.s.mobileCLI.create(e.s.profile, e.w.project, id); err != nil {
		e.w.t.Fatal(err)
	}
	connection := uuid.NewString()
	tab := e.newTab(id, connection, sel.ID)
	record := e.record(id)
	record.Terminal, record.TerminalID = true, tab.id
	record.Launcher, record.Connection = "claude", connection
	record.Account = sel
	e.writeRecord(record)
	// Each terminal's monitor starts with an empty observation (claude_switch.go).
	task := &xTask{id: id, tab: tab, state: &codeLoginObservation{connection: connection}}
	e.tasks = append(e.tasks, task)
	return task
}

func xInstallProxy(t *testing.T, s *Server) string {
	t.Helper()
	p, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	p.Auth = strings.Repeat("secret", 8)
	if err := p.Import("test", "", []byte(`proxies: [{name: qa, type: socks5, server: 192.0.2.1, port: 1}]`), "source", 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := p.Save(s.profile); err != nil {
		t.Fatal(err)
	}
	return p.Sources[0].Nodes[0].ID
}

func newXWorld(t *testing.T, seed int64) *xWorld {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	w := &xWorld{t: t, seed: seed, rng: rand.New(rand.NewSource(seed)), ctx: t.Context()}
	w.project, _ = filepath.EvalSymlinks(t.TempDir())
	w.who = map[string]string{xIdentA.subject(): "A", xIdentB.subject(): "B", xIdentC.subject(): "C"}
	for i, id := range []string{"a", "b"} {
		own := []claudeGuestSnapshot{xIdentA, xIdentB}[i]
		s := environmentFixture(t, home, id)
		node := xInstallProxy(t, s)
		account := enrollObserved(t, s, own)
		e := &xEnv{w: w, name: strings.ToUpper(id), s: s, own: own, node: node, ownIDs: map[string]bool{account.ID: true}}
		e.probe = &r3Probe{truth: own}
		s.claudeAccounts.probe = e.probe.call
		s.preferences.Workspace = w.project
		pin, err := os.ReadFile(filepath.Join(s.profile, "account-owner.json"))
		if err != nil {
			t.Fatal(err)
		}
		e.pin, e.truth, e.stamp = pin, own, 1
		e.hint = r3Hint("1", own, "")
		w.envs[i] = e
		sel := claudeSelection{ID: account.ID, GuestID: account.guestID()}
		verified := w.rng.Intn(10) < 7
		if verified {
			sel.Subject = account.subject()
		}
		task := e.launch(sel)
		if !verified {
			// As in the #7 fixture: a session that opened the login itself
			// and has yet to confirm the account.
			task.tab.mu.Lock()
			task.tab.loginRequested = time.Now()
			task.tab.mu.Unlock()
		}
		w.logf("环境 %s：账号 %s，会话 1 绑定 %s（%s）", e.name, e.name, e.name, map[bool]string{true: "已确认", false: "未确认"}[sel.Subject != ""])
	}
	t.Cleanup(func() {
		for _, sl := range w.slows {
			if !sl.finished {
				close(sl.h.release)
				<-sl.done
			}
		}
		for _, e := range w.envs {
			e.s.terminals.mu.Lock()
			tabs := make([]*terminalSession, 0, len(e.s.terminals.sessions))
			for _, tab := range e.s.terminals.sessions {
				tabs = append(tabs, tab)
			}
			e.s.terminals.mu.Unlock()
			for _, tab := range tabs {
				tab.stopPTY()
			}
		}
	})
	return w
}

// ---- other environment snapshot --------------------------------------------

type xSnapshot struct {
	files map[string]string
	tabs  map[string]string
}

func (e *xEnv) snapshot() xSnapshot {
	snap := xSnapshot{files: map[string]string{}, tabs: map[string]string{}}
	_ = filepath.WalkDir(e.s.profile, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			snap.files[path] = "unreadable"
			return nil
		}
		sum := sha256.Sum256(data)
		snap.files[path] = hex.EncodeToString(sum[:])
		return nil
	})
	e.s.terminals.mu.Lock()
	tabs := make([]*terminalSession, 0, len(e.s.terminals.sessions))
	for _, tab := range e.s.terminals.sessions {
		tabs = append(tabs, tab)
	}
	e.s.terminals.mu.Unlock()
	for _, tab := range tabs {
		conn, acct, notice, shared, live := xTabView(tab)
		snap.tabs[tab.id] = fmt.Sprintf("%s|%s|%s|%s|%v", conn, acct, notice, shared, live)
	}
	return snap
}

func xSnapshotDiff(before, after xSnapshot) []string {
	var diff []string
	for path, sum := range before.files {
		if after.files[path] != sum {
			diff = append(diff, "文件变化 "+filepath.Base(path))
		}
	}
	for path := range after.files {
		if _, ok := before.files[path]; !ok {
			diff = append(diff, "新文件 "+filepath.Base(path))
		}
	}
	for id, view := range before.tabs {
		if after.tabs[id] != view {
			diff = append(diff, "终端变化 "+id)
		}
	}
	for id := range after.tabs {
		if _, ok := before.tabs[id]; !ok {
			diff = append(diff, "新终端 "+id)
		}
	}
	sort.Strings(diff)
	return diff
}

// ---- steps -------------------------------------------------------------------

func (e *xEnv) liveTasks() []*xTask {
	var out []*xTask
	for _, task := range e.tasks {
		if xLive(task.tab) {
			out = append(out, task)
		}
	}
	return out
}

func (w *xWorld) slowOn(tab *terminalSession) *xSlow {
	for _, sl := range w.slows {
		if sl.tab == tab && !sl.finished {
			return sl
		}
	}
	return nil
}

func (w *xWorld) pick(n int) int { return w.rng.Intn(n) }

func (e *xEnv) login() {
	w := e.w
	if e.locked {
		w.logf("%s 已锁定，跳过登录", e.name)
		return
	}
	var reading claudeGuestSnapshot
	switch r := w.rng.Float64(); {
	case r < 0.45:
		reading = e.own
	case r < 0.65:
		reading = e.other().own
	case r < 0.85:
		reading = xIdentC
	}
	e.truth = reading
	e.probe.setTruth(reading)
	e.stamp++
	e.loginTab = nil
	owner, via := "", "登录标记已过期"
	live := e.liveTasks()
	switch r := w.rng.Float64(); {
	case r < 0.55 && len(live) > 0:
		task := live[w.pick(len(live))]
		task.tab.mu.Lock()
		owner = task.tab.connectionID
		task.tab.loginRequested = time.Now()
		task.tab.mu.Unlock()
		e.loginTab = task.tab
		via = "从 " + task.tab.id + " 打开登录"
	case r < 0.75:
		owner, via = uuid.NewString(), "从环境里的其他程序登录"
	}
	e.hint = r3Hint(strconv.Itoa(e.stamp), reading, owner)
	w.logf("%s 登录目录变为 %s（%s）", e.name, w.whoIs(reading.subject()), via)
}

// The monitor's attempt context: locking ends the access epoch and cancels
// whatever check is in flight (claude_switch.go).
func (e *xEnv) attempt() (context.Context, func()) {
	epoch, ok := e.s.account.access()
	if !ok {
		e.w.t.Fatalf("seed %d: attempt while locked", e.w.seed)
	}
	attempt, finish := context.WithCancel(context.WithValue(e.w.ctx, accountEpochKey{}, epoch))
	stop := context.AfterFunc(epoch, finish)
	return attempt, func() { stop(); finish() }
}

func (e *xEnv) taskOf(tab *terminalSession) *xTask {
	for _, task := range e.tasks {
		if task.tab == tab {
			return task
		}
	}
	return nil
}

// One monitor tick for a live task, as watchTerminalAccount runs it: the
// observation follows the stored connection and the newest login hint, and
// enough time has passed since its last probe.
func (e *xEnv) tick() {
	w := e.w
	if e.locked {
		w.logf("%s 已锁定，监视暂停", e.name)
		return
	}
	var ready []*xTask
	for _, task := range e.liveTasks() {
		if w.slowOn(task.tab) == nil {
			ready = append(ready, task)
		}
	}
	if len(ready) == 0 {
		w.logf("%s 没有可检查的终端", e.name)
		return
	}
	task := ready[w.pick(len(ready))]
	record := e.record(task.id)
	task.state.connection = record.Connection
	task.state.current = e.hint
	task.state.nextTry = time.Time{}
	before := task.state.stamp
	statusBefore := ""
	if a := e.accounts().find(record.Account.ID); a != nil {
		statusBefore = a.Status
	}
	ctx, done := e.attempt()
	e.s.observeCodeLoginWithConfirmation(ctx, record.snapshot(), task.state, r3AcceptAll)
	done()
	e.judgeTick(task, record, before, statusBefore)
}

// judgeTick classifies what one monitor tick did to task. It is separate so
// the detectors can be checked against injected faults.
func (e *xEnv) judgeTick(task *xTask, record *mobileRecord, before, statusBefore string) {
	w := e.w
	conn, _, notice, _, live := xTabView(task.tab)
	w.logf("%s 检查 %s（登录目录 %s）→ %s", e.name, task.tab.id, w.whoIs(e.truth.subject()), map[bool]string{true: "运行中", false: "已停止：" + notice}[live])
	subject := e.hint.Subject
	fresh := e.hint.Stamp != before
	switch {
	case fresh && subject != "" && subject != e.own.subject() && live:
		w.find(xMissedBlock, e, "%s 的登录目录已是 %s，检查完成后 %s 仍在运行", e.name, w.whoIs(subject), task.tab.id)
	case fresh && subject == e.own.subject() && !live && notice != "":
		switch {
		case e.loginTab == task.tab && e.hint.Owner != "" && e.hint.Owner != conn:
			w.find(xFalseStop, e, "R3-7d：%s 在本终端登录本人账号后重连，检查把它当成其他终端的登录并停止（%s）", task.tab.id, notice)
		case e.loginTab == task.tab:
			w.find(xFalseStop, e, "%s 在本终端登录本人账号，检查后被停止（%s）", task.tab.id, notice)
		case record.Account.Subject == "":
			w.find(xNote, e, "%s 尚未确认账号，环境里另一处登录了本人账号后被保守停止（%s）", task.tab.id, notice)
		default:
			w.find(xFalseStop, e, "%s 已确认本人账号，另一处再次登录本人账号后被停止（%s）", task.tab.id, notice)
		}
	}
	if a := e.accounts().find(record.Account.ID); a != nil && statusBefore == "ready" && a.Status != "ready" && subject == e.own.subject() {
		w.find(xStatusWrong, e, "登录目录是本人账号，检查后账号列表显示 %q", a.Status)
	}
}

// A check whose status probe answers only later. Locking cancels it when it
// runs on the owner path.
func (e *xEnv) slowStart() {
	w := e.w
	if e.locked {
		w.logf("%s 已锁定，不开始检查", e.name)
		return
	}
	var ready []*xTask
	for _, task := range e.liveTasks() {
		if w.slowOn(task.tab) == nil {
			ready = append(ready, task)
		}
	}
	if len(ready) == 0 {
		w.logf("%s 没有可检查的终端", e.name)
		return
	}
	task := ready[w.pick(len(ready))]
	record := e.record(task.id)
	task.state.connection = record.Connection
	task.state.current = e.hint
	task.state.nextTry = time.Time{}
	owner := record.Connection != "" && e.hint.Owner == record.Connection ||
		e.hint.Owner == "" && e.s.terminals.ownsLoginRequest(task.tab, "default", record.Account.ID == "")
	sl := &xSlow{env: e, task: task, tab: task.tab, owner: owner, reading: e.truth, stamp: e.stamp, done: make(chan bool, 1)}
	sl.h = e.probe.holdNext(e.truth)
	snapshot, state := record.snapshot(), task.state
	ctx, finish := e.attempt()
	go func() {
		defer finish()
		sl.done <- e.s.observeCodeLoginWithConfirmation(ctx, snapshot, state, r3AcceptAll)
	}()
	select {
	case <-sl.h.entered:
		w.slows = append(w.slows, sl)
		w.logf("%s 开始检查 %s，状态读数 %s 暂未返回", e.name, task.tab.id, w.whoIs(sl.reading.subject()))
	case <-sl.done:
		e.probe.mu.Lock()
		for i, h := range e.probe.held {
			if h == sl.h {
				e.probe.held = append(e.probe.held[:i], e.probe.held[i+1:]...)
				break
			}
		}
		e.probe.mu.Unlock()
		w.logf("%s 检查 %s 无需读取状态", e.name, task.tab.id)
	case <-time.After(10 * time.Second):
		w.t.Fatalf("seed %d: check never reached the probe or returned", w.seed)
	}
}

func (e *xEnv) slowRelease() {
	w := e.w
	var mine []*xSlow
	for _, sl := range w.slows {
		if sl.env == e && !sl.finished {
			mine = append(mine, sl)
		}
	}
	if len(mine) == 0 {
		w.logf("%s 没有未返回的检查", e.name)
		return
	}
	sl := mine[w.pick(len(mine))]
	record := e.record(sl.task.id)
	_, _, _, _, liveBefore := xTabView(sl.tab)
	statusBefore := ""
	if a := e.accounts().find(record.Account.ID); a != nil {
		statusBefore = a.Status
	}
	close(sl.h.release)
	select {
	case <-sl.done:
	case <-time.After(30 * time.Second):
		w.t.Fatalf("seed %d: late check did not return", w.seed)
	}
	sl.finished = true
	after := e.record(sl.task.id)
	_, _, notice, _, liveAfter := xTabView(sl.tab)
	statusAfter := ""
	if a := e.accounts().find(after.Account.ID); a != nil {
		statusAfter = a.Status
	}
	w.logf("%s 旧检查返回 %s（%s）", e.name, w.whoIs(sl.reading.subject()), sl.tab.id)
	conflict := sl.reading.subject() != "" && sl.reading.subject() != e.own.subject()
	superseded := e.stamp > sl.stamp && e.truth.subject() == e.own.subject()
	if conflict && superseded {
		if liveBefore && !liveAfter {
			w.find(xStale, e, "#7：%s 已重新登录本人账号，旧检查（读数 %s）返回后停止了 %s（%s）", e.name, w.whoIs(sl.reading.subject()), sl.tab.id, notice)
		}
		if statusBefore == "ready" && statusAfter != "ready" {
			w.find(xStale, e, "#7：%s 已重新登录本人账号，旧检查返回后账号列表变为 %q", e.name, statusAfter)
		}
		if after.Account != record.Account {
			w.find(xStale, e, "#7：旧检查返回后绑定从 %+v 变为 %+v", record.Account, after.Account)
		}
	}
}

func (e *xEnv) lock() {
	w := e.w
	if e.locked {
		w.logf("%s 已锁定", e.name)
		return
	}
	e.s.account.lock()
	e.locked = true
	w.logf("%s 锁定", e.name)
	for _, sl := range w.slows {
		if sl.env != e || sl.finished {
			continue
		}
		select {
		case <-sl.done:
			sl.finished = true
			w.logf("%s 锁定取消了 %s 的检查", e.name, sl.tab.id)
		case <-time.After(10 * time.Second):
			w.find(xInconsistent, e, "锁定后 %s 的检查没有取消", sl.tab.id)
		}
	}
}

func (e *xEnv) unlock() {
	if !e.locked {
		e.w.logf("%s 未锁定", e.name)
		return
	}
	e.s.account.mu.Lock()
	e.s.account.setKey(make([]byte, 32))
	e.s.account.mu.Unlock()
	e.locked = false
	e.w.logf("%s 解锁", e.name)
}

func (e *xEnv) reconnect() {
	live := e.liveTasks()
	if len(live) == 0 {
		e.w.logf("%s 没有运行中的会话可重连", e.name)
		return
	}
	task := live[e.w.pick(len(live))]
	connection := uuid.NewString()
	record := e.record(task.id)
	record.Connection = connection
	e.writeRecord(record)
	task.tab.mu.Lock()
	task.tab.connectionID = connection
	task.tab.mu.Unlock()
	e.w.logf("%s 断网重连，%s 换了新连接", e.name, task.tab.id)
}

// The conversation continues in a new terminal tab; the old tab now serves
// another conversation and keeps its own monitor.
func (e *xEnv) moveTab() {
	live := e.liveTasks()
	if len(live) == 0 {
		e.w.logf("%s 没有运行中的会话可换终端", e.name)
		return
	}
	task := live[e.w.pick(len(live))]
	record := e.record(task.id)
	connection := uuid.NewString()
	next := e.newTab(task.id, connection, record.Account.ID)
	record.TerminalID, record.Connection = next.id, connection
	e.writeRecord(record)
	old := task.tab
	old.mu.Lock()
	old.sharedID, old.connectionID = uuid.NewString(), uuid.NewString()
	old.mu.Unlock()
	e.orphans = append(e.orphans, old)
	task.tab, task.state = next, &codeLoginObservation{connection: connection}
	e.w.logf("%s 会话从 %s 换到 %s", e.name, old.id, next.id)
}

// Selection is the only way work is assigned to an account.
func (e *xEnv) checkSelection(label string, sel claudeSelection, err error) {
	w := e.w
	if err != nil {
		return
	}
	if sel.Subject != "" && sel.Subject != e.own.subject() {
		w.find(xCross, e, "%s：%s 选中了 %s 的身份", label, e.name, w.whoIs(sel.Subject))
	}
	if sel.ID != "" && !e.ownIDs[sel.ID] {
		owner := "未知账号"
		if e.other().ownIDs[sel.ID] {
			owner = e.other().name + " 的账号"
		}
		w.find(xCross, e, "%s：%s 选中了 %s", label, e.name, owner)
	}
}

func (e *xEnv) switchAccount() {
	w := e.w
	for id := range e.other().ownIDs {
		sel, err := e.s.selectClaudeAccount(id, false, w.project)
		if err == nil {
			w.find(xCross, e, "在 %s 切换到 %s 的账号被接受：%+v", e.name, e.other().name, sel)
		}
	}
	if a := e.ownAccount(); a != nil {
		sel, err := e.s.selectClaudeAccount(a.ID, false, w.project)
		e.checkSelection("切换到本环境账号", sel, err)
		w.logf("%s 尝试切换到 %s 的账号（拒绝），再切回本环境账号（%s）", e.name, e.other().name, xErrText(err))
		return
	}
	w.logf("%s 尝试切换到 %s 的账号（拒绝），本环境没有账号", e.name, e.other().name)
}

func xErrText(err error) string {
	if err == nil {
		return "成功"
	}
	return err.Error()
}

// xLaunchTally counts new-task outcomes across all seeds of one run by the
// state they started from, so the summary shows how often each allow path
// and each guarded path actually ran. Counting does not use the random
// sequence.
var xLaunchTally = map[string]int{}

func (e *xEnv) tallyLaunch(outcome string) {
	state := "account deleted"
	if a := e.ownAccount(); a != nil {
		state = "account listed, not joined"
		if a.Enabled {
			state = "account joined, status " + a.Status
		}
	}
	login := "foreign login"
	switch e.truth.subject() {
	case e.own.subject():
		login = "own login"
	case "":
		login = "signed out"
	}
	xLaunchTally[state+" / "+login+" / "+outcome]++
}

// A new task follows prepareMobileLaunch: the scheduled account, or, when the
// environment has none, the default login it detects.
func (e *xEnv) newTask() {
	w := e.w
	if e.locked || len(e.tasks) >= 4 {
		w.logf("%s 不开新任务（锁定或会话已满）", e.name)
		return
	}
	sel, err := e.s.selectTerminalClaudeAccount("claude", "", false, w.project)
	e.checkSelection("新任务", sel, err)
	if err != nil {
		e.tallyLaunch("refused")
		if a := e.ownAccount(); a != nil && a.Enabled && a.Status == "ready" && e.truth.subject() == e.own.subject() {
			w.find(xFalseRefuse, e, "%s 的账号已参与、状态正常，登录目录是本人，新任务仍被拒绝（%s）", e.name, xErrText(err))
		}
		w.logf("%s 新任务未分配账号（%s）", e.name, xErrText(err))
		return
	}
	detected := ""
	if sel.ID == "" {
		ctx, done := e.attempt()
		status, _, ierr := e.s.inspectClaudeDefault(ctx, true)
		done()
		if ierr == nil && status.subject() != "" {
			sel = claudeSelection{GuestID: "default", Subject: status.subject()}
			e.checkSelection("新任务（默认登录）", sel, nil)
		}
		detected = xErrText(ierr)
	}
	if sel.ID == "" && sel.Subject == "" && e.truth.subject() != "" && e.truth.subject() != e.own.subject() {
		w.find(xNoIdentity, e, "%s 没有账号，登录目录是 %s，新任务不带身份校验启动（默认登录检查：%s）", e.name, w.whoIs(e.truth.subject()), detected)
	} else if sel.Subject == "" {
		w.find(xUnchecked, e, "%s %s，登录目录是 %s，新任务不带本人身份校验启动（默认登录检查：%s）", e.name,
			map[bool]string{true: "选中了账号但未带身份", false: "没有账号"}[sel.ID != ""], w.whoIs(e.truth.subject()), detected)
	}
	switch {
	case sel.Subject == e.own.subject():
		e.tallyLaunch("started, owner subject checked")
	case sel.Subject == "":
		e.tallyLaunch("started unchecked")
	default:
		e.tallyLaunch("started on another subject")
	}
	task := e.launch(sel)
	w.logf("%s 新任务 %s 分配到 %s", e.name, task.tab.id, w.whoIs(sel.Subject))
}

func (e *xEnv) endTask() {
	var live []*terminalSession
	for _, task := range e.liveTasks() {
		live = append(live, task.tab)
	}
	for _, tab := range e.orphans {
		if xLive(tab) {
			live = append(live, tab)
		}
	}
	if len(live) == 0 {
		e.w.logf("%s 没有运行中的终端", e.name)
		return
	}
	tab := live[e.w.pick(len(live))]
	tab.mu.Lock()
	tab.closed, tab.conversationEnded = true, true
	tab.mu.Unlock()
	tab.close()
	e.w.logf("%s 结束 %s", e.name, tab.id)
}

func (e *xEnv) reopen() {
	w := e.w
	var ended []*xTask
	for _, task := range e.tasks {
		if !xLive(task.tab) && w.slowOn(task.tab) == nil {
			ended = append(ended, task)
		}
	}
	if len(ended) == 0 {
		w.logf("%s 没有已结束的会话", e.name)
		return
	}
	task := ended[w.pick(len(ended))]
	record := e.record(task.id)
	sel, err := e.s.selectClaudeAccount(record.Account.ID, false, w.project)
	e.checkSelection("重新打开会话", sel, err)
	if err != nil || sel.ID == "" {
		w.logf("%s 重新打开会话未成功（%s）", e.name, xErrText(err))
		return
	}
	connection := uuid.NewString()
	tab := e.newTab(task.id, connection, sel.ID)
	record.TerminalID, record.Connection, record.Account = tab.id, connection, sel
	e.writeRecord(record)
	task.tab, task.state = tab, &codeLoginObservation{connection: connection}
	w.logf("%s 重新打开会话到 %s，账号 %s", e.name, tab.id, w.whoIs(sel.Subject))
}

func xCall(handler func(http.ResponseWriter, *http.Request), method, path, id string, body any) *httptest.ResponseRecorder {
	data, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "http://localhost:17777"+path, strings.NewReader(string(data)))
	r.Header.Set("Content-Type", "application/json")
	if id != "" {
		r.SetPathValue("id", id)
	}
	rec := httptest.NewRecorder()
	handler(rec, r)
	return rec
}

func (e *xEnv) browserEgress() {
	w := e.w
	if e.locked {
		w.logf("%s 已锁定，不改浏览器环境", e.name)
		return
	}
	node := ""
	if w.rng.Intn(2) == 0 {
		node = e.node
	}
	var res *httptest.ResponseRecorder
	if e.browser == "" {
		res = xCall(e.s.createBrowserProfile, "POST", "/api/browser-profiles", "", map[string]any{"name": "x-" + e.name, "proxy_node_id": node})
		var p BrowserProfile
		if res.Code == http.StatusOK && json.Unmarshal(res.Body.Bytes(), &p) == nil {
			e.browser = p.ID
		}
	} else {
		res = xCall(e.s.updateBrowserProfile, "PUT", "/api/browser-profiles/"+e.browser, e.browser, map[string]any{"name": "x-" + e.name, "proxy_node_id": node})
	}
	w.logf("%s 浏览器环境出口改为 %q：%d", e.name, map[bool]string{true: "代理", false: "直连"}[node != ""], res.Code)
	if res.Code != http.StatusOK {
		w.find(xInconsistent, e, "浏览器环境改出口失败：%d %s", res.Code, strings.TrimSpace(res.Body.String()))
		return
	}
	e.s.browserProfiles.mu.Lock()
	store, err := e.s.loadBrowserProfiles()
	e.s.browserProfiles.mu.Unlock()
	if err != nil || store.findIndex(e.browser) < 0 || store.Profiles[store.findIndex(e.browser)].ProxyNodeID != node {
		w.find(xInconsistent, e, "浏览器环境保存后出口不是所选值：%v", err)
	}
}

func (e *xEnv) liveOn(id string) bool {
	for _, item := range e.s.terminals.snapshot() {
		if item["claude_account_id"] == id && item["closed"] == false {
			return true
		}
	}
	return false
}

func (e *xEnv) accountEgress() {
	w := e.w
	a := e.ownAccount()
	if e.locked || a == nil {
		w.logf("%s 不改账号出口（锁定或没有账号）", e.name)
		return
	}
	node := ""
	if a.ProxyNodeID == "" {
		node = e.node
	}
	busy := e.liveOn(a.ID)
	res := xCall(e.s.mutateClaudeAccounts, "POST", "/api/claude/accounts", "", map[string]any{"action": "update", "id": a.ID, "proxy_node_id": node})
	after := e.ownAccount()
	w.logf("%s 账号出口改为 %q：%d", e.name, map[bool]string{true: "代理", false: "直连"}[node != ""], res.Code)
	switch {
	case res.Code == http.StatusOK && busy:
		w.find(xInconsistent, e, "账号仍有终端在运行时出口被改")
	case res.Code == http.StatusOK && (after == nil || after.ProxyNodeID != node):
		w.find(xInconsistent, e, "账号出口保存成功但列表里不是所选值")
	case res.Code != http.StatusOK && after != nil && after.ProxyNodeID != a.ProxyNodeID:
		w.find(xInconsistent, e, "账号出口被拒绝但列表里的出口变了")
	case res.Code != http.StatusOK && !busy:
		w.find(xNote, e, "没有运行中的终端，账号出口仍被拒绝：%s", strings.TrimSpace(res.Body.String()))
	}
}

func (e *xEnv) deleteAccount() {
	w := e.w
	a := e.ownAccount()
	if e.locked || a == nil {
		w.logf("%s 不删除账号（锁定或没有账号）", e.name)
		return
	}
	busy := e.liveOn(a.ID)
	_, err := e.s.deleteClaudeAccount(w.ctx, a.ID)
	deleted := e.accounts().find(a.ID) == nil
	w.logf("%s 删除账号：%s", e.name, xErrText(err))
	switch {
	case deleted && busy:
		w.find(xInconsistent, e, "账号仍有终端在运行时被删除")
	case !deleted && err == nil:
		w.find(xInconsistent, e, "删除账号返回成功但账号仍在列表里")
	case !deleted && !busy:
		w.find(xNote, e, "没有运行中的终端，删除账号仍被拒绝：%v", err)
	}
}

// The user adds the identity the environment detects back to the list.
func (e *xEnv) rejoin() {
	w := e.w
	if e.locked {
		w.logf("%s 已锁定，不加入账号", e.name)
		return
	}
	subject := e.truth.subject()
	err := e.s.joinClaudeDefault(w.ctx, subject)
	w.logf("%s 加入检测到的登录 %s：%s", e.name, w.whoIs(subject), xErrText(err))
	for _, a := range e.accounts().Accounts {
		if a.subject() == e.own.subject() {
			e.ownIDs[a.ID] = true
		}
	}
}

// ---- checks after every step -------------------------------------------------

func (w *xWorld) check() {
	for _, e := range w.envs {
		e.checkEnv()
	}
}

func (e *xEnv) checkEnv() {
	w := e.w
	if pin, _ := os.ReadFile(filepath.Join(e.s.profile, "account-owner.json")); string(pin) != string(e.pin) {
		w.find(xCross, e, "%s 的固定账号记录被改写", e.name)
	}
	// Loaded without t.Fatal: a list the product refuses is a finding here,
	// not the end of the run.
	e.s.claudeAccounts.mu.Lock()
	list, err := e.s.loadClaudeAccounts()
	e.s.claudeAccounts.mu.Unlock()
	if err != nil {
		w.find(xInconsistent, e, "%s 的账号列表读取失败，产品拒绝载入：%v", e.name, err)
		list = claudeAccountList{}
	}
	e.checkAccountList(list)
	if panel, _, err := e.s.claudePanelView(w.ctx); err != nil {
		w.find(xInconsistent, e, "界面账号视图读取失败：%v", err)
	} else {
		if len(panel.Accounts) != len(list.Accounts) {
			w.find(xInconsistent, e, "界面显示 %d 个账号，列表有 %d 个", len(panel.Accounts), len(list.Accounts))
		}
		for _, p := range panel.Accounts {
			if a := list.find(p.ID); a == nil || p.Status != a.Status {
				w.find(xInconsistent, e, "界面账号 %s 的状态 %q 与列表不同", p.ID, p.Status)
			}
			if p.Email != "" && p.Email != e.own.Email {
				w.find(xCross, e, "%s 的界面显示了 %s 的邮箱", e.name, w.whoIs(observedAccount(p.Email).subject()))
			}
		}
	}
	for _, task := range e.tasks {
		record := e.record(task.id)
		if s := record.Account.Subject; s != "" && s != e.own.subject() {
			w.find(xCross, e, "%s 的会话绑定到 %s 的身份", e.name, w.whoIs(s))
		}
		if id := record.Account.ID; id != "" && !e.ownIDs[id] {
			w.find(xCross, e, "%s 的会话绑定到不属于本环境的账号 %s", e.name, id)
		}
		if e.s.recordTerminal(record) != task.tab {
			continue
		}
		conn, acct, _, _, live := xTabView(task.tab)
		if !live {
			continue
		}
		if conn != record.Connection || acct != record.Account.ID {
			w.find(xInconsistent, e, "%s 的终端与会话绑定不一致：终端账号 %q，会话账号 %q", task.tab.id, acct, record.Account.ID)
		}
		if acct != "" && list.find(acct) == nil {
			w.find(xInconsistent, e, "账号已从列表删除，%s 仍在用它运行", task.tab.id)
		}
	}
	e.s.terminals.mu.Lock()
	tabs := make([]*terminalSession, 0, len(e.s.terminals.sessions))
	for _, tab := range e.s.terminals.sessions {
		tabs = append(tabs, tab)
	}
	e.s.terminals.mu.Unlock()
	for _, tab := range tabs {
		if _, acct, _, _, live := xTabView(tab); live && acct != "" && !e.ownIDs[acct] {
			w.find(xCross, e, "%s 的终端 %s 在不属于本环境的账号上运行", e.name, tab.id)
		}
	}
}

func (e *xEnv) checkAccountList(list claudeAccountList) {
	w := e.w
	if len(list.Accounts) > 1 {
		w.find(xCross, e, "%s 的账号列表有 %d 个账号", e.name, len(list.Accounts))
	}
	for _, a := range list.Accounts {
		switch subject := a.subject(); {
		case subject == "":
			w.find(xInconsistent, e, "%s 的账号列表出现未确认身份的账号 %s", e.name, a.ID)
		case subject != e.own.subject():
			w.find(xCross, e, "%s 的账号列表出现 %s（%s）", e.name, w.whoIs(subject), a.Status)
		}
	}
}

// ---- runner --------------------------------------------------------------------

type xOp struct {
	name   string
	weight int
	run    func(*xEnv)
}

var xOps = []xOp{
	{"login", 16, (*xEnv).login},
	{"tick", 20, (*xEnv).tick},
	{"slow-start", 6, (*xEnv).slowStart},
	{"slow-release", 6, (*xEnv).slowRelease},
	{"lock", 5, (*xEnv).lock},
	{"unlock", 8, (*xEnv).unlock},
	{"reconnect", 8, (*xEnv).reconnect},
	{"move-terminal", 3, (*xEnv).moveTab},
	{"switch-account", 5, (*xEnv).switchAccount},
	{"new-task", 4, (*xEnv).newTask},
	{"end-task", 5, (*xEnv).endTask},
	{"reopen", 4, (*xEnv).reopen},
	{"browser-egress", 4, (*xEnv).browserEgress},
	{"account-egress", 4, (*xEnv).accountEgress},
	{"delete-account", 4, (*xEnv).deleteAccount},
	{"rejoin", 3, (*xEnv).rejoin},
}

func (w *xWorld) run(steps int) {
	total := 0
	for _, op := range xOps {
		total += op.weight
	}
	for w.step = 1; w.step <= steps; w.step++ {
		e := w.envs[w.pick(2)]
		r := w.pick(total)
		var op xOp
		for _, candidate := range xOps {
			if r < candidate.weight {
				op = candidate
				break
			}
			r -= candidate.weight
		}
		other := e.other().snapshot()
		op.run(e)
		if diff := xSnapshotDiff(other, e.other().snapshot()); len(diff) > 0 {
			w.find(xCross, e, "在 %s 执行 %s 后，%s 发生变化：%s", e.name, op.name, e.other().name, strings.Join(diff, "；"))
		}
		w.check()
		if w.crossed() {
			return
		}
	}
	// Every late check answers before the run ends.
	w.step = steps + 1
	for _, e := range w.envs {
		for {
			pending := false
			for _, sl := range w.slows {
				pending = pending || sl.env == e && !sl.finished
			}
			if !pending {
				break
			}
			e.slowRelease()
		}
		if e.locked {
			e.unlock()
		}
	}
	w.check()
}

type xSample struct {
	Version  string     `json:"version"`
	Seed     int64      `json:"seed"`
	Steps    int        `json:"steps"`
	Class    string     `json:"class"`
	Findings []xFinding `json:"findings"`
	Trace    []string   `json:"trace"`
}

func TestR3CrossModuleProperty(t *testing.T) {
	base := r3EnvInt("HAVEN_R3_X_SEED", 20261800)
	runs := int(r3EnvInt("HAVEN_R3_X_RUNS", 1000))
	steps := int(r3EnvInt("HAVEN_R3_X_STEPS", 40))
	dir := os.Getenv("HAVEN_R3_X_DIR")
	version := os.Getenv("HAVEN_R3_X_VERSION")
	seeds := make([]int64, 0, runs)
	if only := os.Getenv("HAVEN_R3_X_ONLY"); only != "" {
		n, err := strconv.ParseInt(only, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		seeds = append(seeds, n)
	} else {
		for i := 0; i < runs; i++ {
			seeds = append(seeds, base+int64(i))
		}
	}
	clear(xLaunchTally)
	counts := map[string]int{}
	firstSeeds := map[string][]int64{}
	allSeeds := map[string][]int64{}
	examples := map[string]string{}
	stopped := false
	for _, seed := range seeds {
		if stopped {
			break
		}
		var w *xWorld
		t.Run(strconv.FormatInt(seed, 10), func(t *testing.T) {
			w = newXWorld(t, seed)
			w.run(steps)
			if w.crossed() {
				t.Errorf("重大问题：种子 %d 出现串账户\n%s", seed, strings.Join(w.trace, "\n"))
				stopped = true
			}
		})
		classes := map[string]bool{}
		for _, f := range w.findings {
			classes[f.Class] = true
			if _, ok := examples[f.Class]; !ok {
				examples[f.Class] = fmt.Sprintf("seed %d step %d env %s: %s", seed, f.Step, f.Env, f.Detail)
			}
		}
		for class := range classes {
			counts[class]++
			allSeeds[class] = append(allSeeds[class], seed)
			if len(firstSeeds[class]) < 20 {
				firstSeeds[class] = append(firstSeeds[class], seed)
			}
			if dir != "" && len(firstSeeds[class]) <= 5 && firstSeeds[class][len(firstSeeds[class])-1] == seed {
				sample := xSample{Version: version, Seed: seed, Steps: steps, Class: class, Findings: w.findings, Trace: w.trace}
				data, _ := json.MarshalIndent(sample, "", "  ")
				name := fmt.Sprintf("%s-%d.json", xClassFile(class), seed)
				if err := os.MkdirAll(dir, 0o755); err == nil {
					_ = os.WriteFile(filepath.Join(dir, name), data, 0o644)
				}
			}
		}
	}
	classes := make([]string, 0, len(counts))
	for class := range counts {
		classes = append(classes, class)
	}
	sort.Strings(classes)
	t.Logf("cross-module property: %d seeds from %d, %d steps each, version %q", len(seeds), seeds[0], steps, version)
	tally := make([]string, 0, len(xLaunchTally))
	for k := range xLaunchTally {
		tally = append(tally, k)
	}
	sort.Strings(tally)
	for _, k := range tally {
		t.Logf("NEWTASK %s = %d", k, xLaunchTally[k])
	}
	if len(classes) == 0 {
		t.Logf("no findings")
	}
	if dir != "" {
		// Every failing seed of every class, one per line, so that no seed
		// is lost beyond the first 20 in the log and the first 5 samples.
		for _, class := range classes {
			var b strings.Builder
			for _, seed := range allSeeds[class] {
				fmt.Fprintf(&b, "%d\n", seed)
			}
			if err := os.MkdirAll(dir, 0o755); err == nil {
				_ = os.WriteFile(filepath.Join(dir, xClassFile(class)+"-seeds.txt"), []byte(b.String()), 0o644)
			}
		}
	}
	for _, class := range classes {
		t.Logf("SUMMARY class=%s seeds=%d first=%v example=%s", xClassFile(class), counts[class], firstSeeds[class], examples[class])
		if class != xNote && class != xCross {
			t.Errorf("%s：%d 个种子（例：%s）", class, counts[class], examples[class])
		}
	}
}

func xClassFile(class string) string {
	switch class {
	case xCross:
		return "crossing"
	case xMissedBlock:
		return "missed-block"
	case xFalseStop:
		return "false-stop"
	case xStale:
		return "stale-result"
	case xStatusWrong:
		return "status-wrong"
	case xInconsistent:
		return "inconsistent"
	case xNoIdentity:
		return "no-identity-launch"
	case xUnchecked:
		return "unchecked-launch"
	case xFalseRefuse:
		return "false-refuse"
	default:
		return "note"
	}
}
