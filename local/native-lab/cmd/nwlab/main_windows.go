// Command nwlab is the Windows side of the native window experiment.
//
//	A: baseline, front               read window and process metadata only
//	A: observe, click                unattended runs: also bring B's window forward
//	B: whoami, attest, shell, activate, window
//
// It takes no password, starts nothing as another user, changes no permission
// and prints no user name, SID, path or window title.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"havenlab/judge"
)

const claudeFamily = "Claude_pzs8sxrjxfjjc"

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	wtsapi32 = windows.NewLazySystemDLL("wtsapi32.dll")

	getPackageFullName  = kernel32.NewProc("GetPackageFullName")
	getForegroundWindow = user32.NewProc("GetForegroundWindow")
	setForegroundWindow = user32.NewProc("SetForegroundWindow")
	enumWindows         = user32.NewProc("EnumWindows")
	isWindowVisible     = user32.NewProc("IsWindowVisible")
	getWindow           = user32.NewProc("GetWindow")
	getWindowRect       = user32.NewProc("GetWindowRect")
	getThreadPID        = user32.NewProc("GetWindowThreadProcessId")
	wtsFreeMemoryEx     = wtsapi32.NewProc("WTSFreeMemoryExW")
	getClassName        = user32.NewProc("GetClassNameW")
	wtsEnumerate        = wtsapi32.NewProc("WTSEnumerateProcessesExW")
)

func main() {
	if len(os.Args) < 2 {
		fail(errors.New("usage: nwlab whoami|attest|shell|activate|window|baseline|observe|front"))
	}
	runtime.LockOSThread()
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "whoami":
		err = whoami()
	case "attest":
		err = attest(args)
	case "shell":
		err = shellStart(args)
	case "activate":
		err = activate(args)
	case "window":
		err = testWindow(args)
	case "baseline":
		err = baseline(args)
	case "observe":
		err = observe(args)
	case "front-kind":
		h, _, _ := getForegroundWindow.Call()
		o := observer{name: "claude.exe"}
		_, q := o.sample(h)
		fmt.Println(o.kind(q))
	case "click":
		err = clickB(args)
	case "front":
		err = front(args)
	default:
		err = errors.New("unknown command")
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	var p *os.PathError
	if errors.As(err, &p) { // the path would show a user name
		err = fmt.Errorf("%s: %w", p.Op, p.Err)
	}
	fmt.Fprintln(os.Stderr, "nwlab:", err)
	os.Exit(1)
}

func show(v any) error {
	b, err := json.Marshal(v)
	if err == nil {
		fmt.Println(string(b))
	}
	return err
}

func save(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

type process struct {
	PID     uint32
	Parent  uint32
	Session uint32
	SID     string
	Name    string
	Created uint64
}

type wtsProcess struct {
	session, pid uint32
	name         *uint16
	sid          *windows.SID
}

// processes joins two unprivileged lists. WTS gives owner and session,
// NtQuerySystemInformation gives the creation time. Neither needs a handle to
// another user's process, which a standard user cannot open.
func processes() (map[uint32]process, error) {
	kernel, err := kernelList()
	if err != nil {
		return nil, err
	}
	var list *wtsProcess
	var n, level uint32
	r, _, e := wtsEnumerate.Call(0, uintptr(unsafe.Pointer(&level)), 0xFFFFFFFE, uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return nil, fmt.Errorf("process list: %w", e)
	}
	defer wtsFreeMemoryEx.Call(0, uintptr(unsafe.Pointer(list)), uintptr(n))
	out := map[uint32]process{}
	for _, p := range unsafe.Slice(list, n) {
		q := process{PID: p.pid, Session: p.session, Name: windows.UTF16PtrToString(p.name), Created: kernel[p.pid].Created, Parent: kernel[p.pid].Parent}
		if p.sid != nil && p.sid.IsValid() {
			q.SID = p.sid.String()
		}
		out[p.pid] = q
	}
	return out, nil
}

func kernelList() (map[uint32]process, error) {
	for size := uint32(1 << 20); size <= 1<<26; size *= 2 {
		buf := make([]byte, size)
		var need uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buf[0]), size, &need)
		if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("creation times: %w", err)
		}
		out := map[uint32]process{}
		for off := uint32(0); ; {
			p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buf[off]))
			out[uint32(p.UniqueProcessID)] = process{Created: uint64(p.CreateTime), Parent: uint32(p.InheritedFromUniqueProcessID)}
			if p.NextEntryOffset == 0 {
				return out, nil
			}
			off += p.NextEntryOffset
		}
	}
	return nil, errors.New("creation times: list too large")
}

func session() uint32 {
	var s uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &s) != nil {
		return 0
	}
	return s
}

func mySID() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

func whoami() error {
	t := windows.GetCurrentProcessToken()
	groups, err := t.GetTokenGroups()
	if err != nil {
		return err
	}
	admin, interactive := false, false
	for _, g := range groups.AllGroups() {
		admin = admin || g.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid)
		interactive = interactive || g.Sid.IsWellKnown(windows.WinInteractiveSid)
	}
	return show(map[string]any{"session": session(), "elevated": t.IsElevated(), "admin_group": admin, "interactive_sid": interactive})
}

// record is what B says about its own processes. A joins it by PID and
// creation time, so it is evidence from B's side and not an independent check.
type record struct {
	PID     uint32
	Created uint64
	Package string
	Image   string
	SID     string
}

func imagePath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func packageName(pid uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 256)
	n := uint32(len(buf))
	r, _, _ := getPackageFullName.Call(uintptr(h), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0])))
	if r == 15700 { // APPMODEL_ERROR_NO_PACKAGE
		return "", nil
	}
	if r != 0 {
		return "", windows.Errno(r)
	}
	return windows.UTF16ToString(buf), nil
}

func tokenOwner(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var t windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &t) != nil {
		return ""
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return ""
	}
	return u.User.Sid.String()
}

func attest(args []string) error {
	f := flag.NewFlagSet("attest", flag.ExitOnError)
	name, out := f.String("name", "claude.exe", "process name"), f.String("out", "", "file for A")
	f.Parse(args)
	me, err := mySID()
	if err != nil {
		return err
	}
	ps, err := processes()
	if err != nil {
		return err
	}
	var rs []record
	for _, p := range ps {
		// The system list hides the owner of sandboxed helpers: ask the process.
		if !strings.EqualFold(p.Name, *name) || p.SID != me && (p.SID != "" || tokenOwner(p.PID) != me) {
			continue
		}
		if pkg, err := packageName(p.PID); err == nil {
			rs = append(rs, record{p.PID, p.Created, pkg, imagePath(p.PID), me})
		}
	}
	return save(*out, rs)
}

func shellStart(args []string) error {
	f := flag.NewFlagSet("shell", flag.ExitOnError)
	app := f.String("app", claudeFamily+"!Claude", "application ID")
	f.Parse(args)
	p, err := windows.UTF16PtrFromString(`shell:AppsFolder\` + *app)
	if err != nil {
		return err
	}
	ole32.NewProc("CoInitializeEx").Call(0, 2)
	r, _, _ := shell32.NewProc("ShellExecuteW").Call(0, 0, uintptr(unsafe.Pointer(p)), 0, 0, windows.SW_SHOWNORMAL)
	return show(map[string]any{"api": "ShellExecute", "accepted": r > 32, "code": r})
}

func activate(args []string) error {
	f := flag.NewFlagSet("activate", flag.ExitOnError)
	app := f.String("app", claudeFamily+"!Claude", "application ID")
	f.Parse(args)
	id, err := windows.UTF16PtrFromString(*app)
	if err != nil {
		return err
	}
	ole32.NewProc("CoInitializeEx").Call(0, 2)
	clsid := windows.GUID{Data1: 0x45BA127D, Data2: 0x10A8, Data3: 0x46EA, Data4: [8]byte{0x8A, 0xB7, 0x56, 0xEA, 0x90, 0x78, 0x94, 0x3C}}
	iid := windows.GUID{Data1: 0x2e941141, Data2: 0x7f97, Data3: 0x4756, Data4: [8]byte{0xba, 0x1d, 0x9d, 0xec, 0xde, 0x89, 0x4a, 0x3d}}
	var m *struct{ vtbl *[4]uintptr }
	hr, _, _ := ole32.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&clsid)), 0, 4, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&m)))
	if hr != 0 {
		return show(map[string]any{"api": "ActivateApplication", "step": "create", "hresult": fmt.Sprintf("0x%08X", uint32(hr))})
	}
	var pid uint32
	hr, _, _ = syscall.SyscallN(m.vtbl[3], uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(id)), 0, 0, uintptr(unsafe.Pointer(&pid)))
	runtime.KeepAlive(id)
	owner := "unknown"
	if ps, err := processes(); err == nil && pid != 0 {
		if me, err := mySID(); err == nil && ps[pid].SID != "" {
			owner = map[bool]string{true: "caller", false: "someone else"}[ps[pid].SID == me]
		}
	}
	return show(map[string]any{"api": "ActivateApplication", "step": "activate", "hresult": fmt.Sprintf("0x%08X", uint32(hr)), "returned_process": pid != 0, "process_owner": owner})
}

// before is the state just before the request.
type before struct {
	Name      string
	At        time.Time
	Processes []judge.Ident
	Front     uint64
}

func baseline(args []string) error {
	f := flag.NewFlagSet("baseline", flag.ExitOnError)
	name, out := f.String("name", "claude.exe", "process name"), f.String("out", "", "file")
	f.Parse(args)
	ps, err := processes()
	if err != nil {
		return err
	}
	h, _, _ := getForegroundWindow.Call()
	b := before{Name: *name, At: time.Now(), Front: uint64(h)}
	for _, p := range ps {
		if strings.EqualFold(p.Name, *name) {
			b.Processes = append(b.Processes, judge.Ident{PID: p.PID, Created: p.Created})
		}
	}
	return save(*out, b)
}

type window struct {
	h            uintptr
	pid          uint32
	large, shown bool
	console      bool
}

func describe(h uintptr) window {
	w := window{h: h}
	getThreadPID.Call(h, uintptr(unsafe.Pointer(&w.pid)))
	v, _, _ := isWindowVisible.Call(h)
	owner, _, _ := getWindow.Call(h, 4) // GW_OWNER: dialogs and menus have one
	var r struct{ l, t, r, b int32 }
	getWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	class := make([]uint16, 64)
	getClassName.Call(h, uintptr(unsafe.Pointer(&class[0])), 64)
	w.console = windows.UTF16ToString(class) == "ConsoleWindowClass" // Claude Code is claude.exe too
	w.shown = v != 0
	w.large = owner == 0 && r.r-r.l >= 400 && r.b-r.t >= 300
	return w
}

var (
	found   []window
	collect = windows.NewCallback(func(h, _ uintptr) uintptr {
		if w := describe(h); w.shown && w.large && !w.console {
			found = append(found, w)
		}
		return 1
	})
)

func largeWindows() []window {
	found = nil
	enumWindows.Call(collect, 0)
	return found
}

type observer struct {
	b, me   string
	name    string
	plain   bool      // the lab's own test window, never a result about Claude
	exe     string    // classic install: B's program file
	trusted judge.Tri // the caller's signature check of that file or package
	records []record
}

// fill completes owners the system list hides from an ordinary user, from the
// process itself or from what B recorded for the same PID and creation time.
func (o observer) fill(ps map[uint32]process) {
	for id, p := range ps {
		if p.SID != "" || !strings.EqualFold(p.Name, o.name) {
			continue
		}
		p.SID = tokenOwner(p.PID)
		for _, r := range o.records {
			if p.SID == "" && r.PID == p.PID && r.Created == p.Created && r.SID == o.b {
				p.SID = r.SID
			}
		}
		ps[id] = p
	}
}

func (o observer) owner(sid string) judge.Owner {
	switch sid {
	case "":
		return judge.UnknownOwner
	case o.b:
		return judge.B
	case o.me:
		return judge.A
	}
	return judge.Other
}

func (o observer) sample(h uintptr) (judge.Sample, process) {
	s := judge.Sample{Owner: judge.UnknownOwner, Target: judge.Unknown, Session: judge.Unknown, Signature: judge.Unknown, Package: judge.Unknown, Large: judge.Unknown}
	if h == 0 {
		return s, process{}
	}
	w := describe(h)
	ps, err := processes()
	o.fill(ps)
	p, ok := ps[w.pid]
	if err != nil || !ok {
		return s, process{}
	}
	s.Seen, s.Window, s.PID, s.Created, s.Owner = true, uint64(h), p.PID, p.Created, o.owner(p.SID)
	s.Session, s.Large = tri(p.Session == session()), tri(w.shown && w.large)
	s.Target = tri(strings.EqualFold(p.Name, o.name) && !w.console)
	if s.Target != judge.Yes {
		s.Signature, s.Package = judge.No, judge.No
		return s, p
	}
	if o.plain {
		s.Signature, s.Package = judge.Yes, judge.Yes
		return s, p
	}
	pkg, err := packageName(p.PID)
	image := imagePath(p.PID)
	if err != nil { // A may not open B's process: use what B recorded about it
		for _, r := range o.records {
			if r.PID == p.PID && r.Created == p.Created && r.SID == p.SID {
				pkg, image, err = r.Package, r.Image, nil
			}
		}
	}
	if err != nil {
		return s, p
	}
	if o.exe != "" {
		s.Package = tri(pkg == "" && strings.EqualFold(image, o.exe))
	} else {
		s.Package = tri(strings.HasPrefix(pkg, "Claude_") && strings.HasSuffix(pkg, "_pzs8sxrjxfjjc"))
	}
	if s.Package == judge.Yes {
		s.Signature = o.trusted // a matching name or path alone proves no publisher
	}
	return s, p
}

// body is the owner of the window's process and of every helper below it.
func (o observer) body(ps map[uint32]process, root uint32) judge.Owner {
	owner, helpers, hidden := o.owner(ps[root].SID), 0, false
	for _, p := range ps {
		if p.PID == root || !strings.EqualFold(p.Name, o.name) {
			continue
		}
		for q, n := p, 0; n < 10; n++ {
			up, ok := ps[q.Parent]
			if !ok || up.Created > q.Created {
				break
			}
			if up.PID == root {
				switch helpers++; o.owner(p.SID) {
				case owner:
				case judge.UnknownOwner:
					hidden = true
				default:
					return judge.Mixed
				}
				break
			}
			q = up
		}
	}
	if hidden || helpers == 0 && !o.plain {
		return judge.UnknownOwner
	}
	return owner
}

func tri(b bool) judge.Tri {
	if b {
		return judge.Yes
	}
	return judge.No
}

// kind names the program in front without revealing which private one it is.
func (o observer) kind(p process) string {
	switch n := strings.ToLower(p.Name); n {
	case "":
		return "none"
	case strings.ToLower(o.name):
		return "target of " + string(o.owner(p.SID))
	case "msedge.exe", "chrome.exe", "firefox.exe":
		return "browser of " + string(o.owner(p.SID))
	case "explorer.exe", "searchhost.exe", "startmenuexperiencehost.exe", "windowsterminal.exe", "conhost.exe", "applicationframehost.exe", "shellhost.exe":
		return strings.TrimSuffix(n, ".exe")
	}
	return "another program"
}

type options struct {
	o        *observer
	was      before
	known    bool
	wait     time.Duration
	in       judge.Input
	openable bool
	attest   string
	switched string
}

// refresh reads what B last recorded about its own processes. B may be
// replacing the file, so a failed read keeps the earlier records.
func (p *options) refresh() {
	var r []record
	if raw, err := os.ReadFile(p.attest); err == nil && json.Unmarshal(raw, &r) == nil {
		p.o.records = r
	}
}

func parse(name string, args []string) (options, error) {
	f := flag.NewFlagSet(name, flag.ExitOnError)
	b := f.String("b", "", "SID of B, or set HAVEN_LAB_B")
	base, rec := f.String("baseline", "", "file from baseline"), f.String("attest", "", "file from B")
	proc := f.String("name", "claude.exe", "process name")
	plain := f.Bool("plain", false, "the lab's own window")
	exe := f.String("exe", "", "classic install: B's program file")
	trusted := f.String("trusted", "unknown", "publisher's signature checked just now: yes, no, unknown")
	wait := f.Duration("wait", 30*time.Second, "how long to look")
	requested := f.Bool("requested", false, "a start as B was asked for")
	accepted := f.String("accepted", "unknown", "that request went through")
	switched := f.String("switched", "unknown", "A left their desktop: yes, no, unknown, or ask")
	typed := f.String("typed", "unknown", "observe only: result of a typing check")
	page := f.String("page", "", "observe only: chat or welcome")
	f.Parse(args)
	if *b == "" {
		*b = os.Getenv("HAVEN_LAB_B")
	}
	me, err := mySID()
	if err != nil || *b == "" || *b == me {
		return options{}, errors.New("needs the SID of B, different from the current user")
	}
	p := options{o: &observer{b: *b, me: me, name: *proc, plain: *plain, exe: *exe, trusted: judge.Tri(*trusted)}, wait: *wait}
	p.attest, p.switched = *rec, *switched
	p.refresh()
	raw, err := os.ReadFile(*base)
	p.known = err == nil && json.Unmarshal(raw, &p.was) == nil && strings.EqualFold(p.was.Name, *proc) && time.Since(p.was.At) < 15*time.Minute
	p.in = judge.Input{Requested: *requested, Accepted: judge.Tri(*accepted), Switched: judge.Tri(*switched), Operable: judge.Tri(*typed), Page: judge.Page(*page),
		Mirrored: judge.No, Before: p.was.Processes, BeforeKnown: p.known, ActivatedA: judge.Unknown}
	if v, _, _ := user32.NewProc("GetSystemMetrics").Call(0x1000); v != 0 { // SM_REMOTESESSION
		p.in.Mirrored = judge.Yes
	}
	return p, nil
}

// watch looks at the front window every round and remembers if A's Claude
// ever took it, even when a window of B turns up later.
func (p *options) watch(until func() bool) {
	if p.known {
		p.in.ActivatedA = judge.No
	}
	for end := time.Now().Add(p.wait); time.Now().Before(end) && !until(); time.Sleep(250 * time.Millisecond) {
		h, _, _ := getForegroundWindow.Call()
		if s, _ := p.o.sample(h); s.Owner == judge.A && s.Target == judge.Yes && (!p.known || uint64(h) != p.was.Front) {
			p.in.ActivatedA = judge.Yes
		}
	}
}

// first records the chosen window with the process list of that moment.
func (p *options) first(h uintptr) {
	var ps map[uint32]process
	for n := 0; ; n++ { // B's record of a new helper can be a moment behind
		p.refresh()
		p.in.First, _ = p.o.sample(h)
		var err error
		if ps, err = processes(); err != nil || !p.in.First.Seen {
			return
		}
		p.o.fill(ps)
		hidden := p.in.First.Target == judge.Yes && p.in.First.Package == judge.Unknown
		for _, q := range ps {
			hidden = hidden || q.SID == "" && strings.EqualFold(q.Name, p.o.name)
		}
		if !hidden || n == 6 {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	for _, q := range ps {
		if strings.EqualFold(q.Name, p.o.name) {
			p.in.Now = append(p.in.Now, judge.Proc{Ident: judge.Ident{PID: q.PID, Created: q.Created}, Owner: p.o.owner(q.SID)})
		}
	}
	p.in.Body = p.o.body(ps, p.in.First.PID)
	if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.in.First.PID); err == nil {
		windows.CloseHandle(h)
		p.openable = true
	}
}

// observe is for the unattended run. It chooses B's window by itself and
// brings it forward the way a click on it would.
func observe(args []string) error {
	p, err := parse("observe", args)
	if err != nil {
		return err
	}
	if p.in.Mirrored == judge.Yes { // nobody is looking at a hosted machine's screen
		p.in.Mirrored = judge.Unknown
	}
	var h uintptr
	p.watch(func() bool {
		ps, err := processes()
		if err != nil {
			return false
		}
		for _, w := range largeWindows() {
			if ps[w.pid].SID == p.o.b && strings.EqualFold(ps[w.pid].Name, p.o.name) {
				h = w.h
				return true
			}
		}
		return false
	})
	if h == 0 {
		return p.report("not looked at")
	}
	time.Sleep(2 * time.Second) // let it settle, and see who holds the front
	front, _, _ := getForegroundWindow.Call()
	s, q := p.o.sample(front)
	if s.Owner == judge.A && s.Target == judge.Yes && uint64(front) != p.was.Front {
		p.in.ActivatedA = judge.Yes
	}
	alone := p.o.kind(q)
	p.first(h)
	if p.in.ActivatedA != judge.Yes {
		raise(h)
	}
	front, _, _ = getForegroundWindow.Call()
	p.in.After, _ = p.o.sample(front)
	return p.report(alone)
}

// front is for a person. It never moves focus: click the window during the
// countdown, type when told, and answer afterwards.
func front(args []string) error {
	p, err := parse("front", args)
	if err != nil {
		return err
	}
	start := time.Now()
	p.watch(func() bool {
		fmt.Fprintf(os.Stderr, "\r请点选目标窗口，%2d 秒后采样 ", int((p.wait - time.Since(start)).Seconds()))
		return false
	})
	h, _, _ := getForegroundWindow.Call()
	p.first(h)
	fmt.Fprintln(os.Stderr, "\n已采样。若确认是 B 的窗口，请在 15 秒内输入一小段虚构中文后删除，不要发送，并停留在该窗口")
	time.Sleep(15 * time.Second)
	h, _, _ = getForegroundWindow.Call()
	p.refresh()
	p.in.After, _ = p.o.sample(h)
	p.in.Operable = ask("文字是否正常出现在该窗口？y 是 / n 否 / 其他 不确定：")
	switch ask("该窗口是 Chat 主界面吗？y 是 / n 只有欢迎或登录页 / 其他 不确定：") {
	case judge.Yes:
		p.in.Page = judge.Chat
	case judge.No:
		p.in.Page = judge.Welcome
	}
	if p.switched == "ask" {
		p.in.Switched = ask("从运行到现在，有没有切换过 Windows 用户？y 有 / n 没有 / 其他 不确定：")
	}
	return p.report("")
}

func ask(q string) judge.Tri {
	fmt.Fprint(os.Stderr, q)
	var a string
	fmt.Scanln(&a)
	switch strings.ToLower(a) {
	case "y":
		return judge.Yes
	case "n":
		return judge.No
	}
	return judge.Unknown
}

func (p options) report(alone string) error {
	count := map[judge.Owner]int{}
	for _, q := range p.in.Now {
		count[q.Owner]++
	}
	s := p.in.First
	_, q := p.o.sample(uintptr(p.in.After.Window))
	return show(map[string]any{
		"target": map[bool]string{true: "lab test window", false: "claude"}[p.o.plain],
		"seen":   s.Seen, "owner": s.Owner, "body_owner": p.in.Body, "same_session": s.Session, "installation_matches": s.Package, "signature": s.Signature,
		"large_window": s.Large, "front_before_any_action": alone, "front_at_second_look": p.o.kind(q), "a_window_came_up": p.in.ActivatedA,
		"switched_user": p.in.Switched, "remote_session": p.in.Mirrored, "process_openable_by_A": p.openable, "processes": count, "result": judge.Decide(p.in)})
}

// raise brings a window forward, by a click on its title bar if Windows
// refuses the plain request, and only when nothing else covers that spot.
func raise(h uintptr) bool {
	setForegroundWindow.Call(h)
	time.Sleep(time.Second)
	if f, _, _ := getForegroundWindow.Call(); f == h {
		return true
	}
	return press(h, 0.5, 0.03)
}

func press(h uintptr, fx, fy float64) bool {
	var r struct{ l, t, r, b int32 }
	getWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	x, y := r.l+int32(fx*float64(r.r-r.l)), r.t+int32(fy*float64(r.b-r.t))
	at, _, _ := user32.NewProc("WindowFromPoint").Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	if top, _, _ := user32.NewProc("GetAncestor").Call(at, 2); top != h {
		return false
	}
	user32.NewProc("SetCursorPos").Call(uintptr(x), uintptr(y))
	mouse := user32.NewProc("mouse_event")
	mouse.Call(2, 0, 0, 0, 0)
	mouse.Call(4, 0, 0, 0, 0)
	time.Sleep(time.Second)
	f, _, _ := getForegroundWindow.Call()
	return f == h
}

// clickB clicks in B's window for the unattended run.
func clickB(args []string) error {
	f := flag.NewFlagSet("click", flag.ExitOnError)
	name := f.String("name", "claude.exe", "process name")
	x, y := f.Float64("x", 0.5, "across"), f.Float64("y", 0.03, "down")
	f.Parse(args)
	b := os.Getenv("HAVEN_LAB_B")
	me, err := mySID()
	if err != nil || b == "" || b == me {
		return errors.New("needs the SID of B in HAVEN_LAB_B")
	}
	ps, err := processes()
	if err != nil {
		return err
	}
	o := observer{b: b, me: me, name: *name}
	for _, w := range largeWindows() {
		if ps[w.pid].SID == b && strings.EqualFold(ps[w.pid].Name, *name) {
			ok := raise(w.h) && press(w.h, *x, *y)
			h, _, _ := getForegroundWindow.Call()
			_, q := o.sample(h)
			return show(map[string]any{"window": true, "target_in_front": ok, "front": o.kind(q)})
		}
	}
	return show(map[string]any{"window": false, "target_in_front": false})
}

func testWindow(args []string) error {
	f := flag.NewFlagSet("window", flag.ExitOnError)
	out := f.String("out", "", "file that receives the typed text")
	life := f.Duration("life", 40*time.Second, "close after this time")
	f.Parse(args)
	return runTestWindow(filepath.Clean(*out), *life)
}
