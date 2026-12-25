// Command nwlab is the Windows side of the native window experiment.
//
//	A: baseline, observe, front      read window and process metadata only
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

func fail(err error) { fmt.Fprintln(os.Stderr, "nwlab:", err); os.Exit(1) }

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
	created, err := creationTimes()
	if err != nil {
		return nil, err
	}
	var list *wtsProcess
	var n, level uint32
	r, _, e := wtsEnumerate.Call(0, uintptr(unsafe.Pointer(&level)), 0xFFFFFFFE, uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return nil, fmt.Errorf("process list: %w", e)
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(list)))
	out := map[uint32]process{}
	for _, p := range unsafe.Slice(list, n) {
		q := process{PID: p.pid, Session: p.session, Name: windows.UTF16PtrToString(p.name), Created: created[p.pid]}
		if p.sid != nil && p.sid.IsValid() {
			q.SID = p.sid.String()
		}
		out[p.pid] = q
	}
	return out, nil
}

func creationTimes() (map[uint32]uint64, error) {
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
		out := map[uint32]uint64{}
		for off := uint32(0); ; {
			p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buf[off]))
			out[uint32(p.UniqueProcessID)] = uint64(p.CreateTime)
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
		if p.SID != me || !strings.EqualFold(p.Name, *name) {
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
	iid := windows.GUID{Data1: 0x2e941141, Data2: 0x7f97, Data3: 0x4756, Data4: [8]byte{0xba, 0x1d, 0x9d, 0xec, 0xde, 0x89, 0x4a, 0x3f}}
	var m *struct{ vtbl *[4]uintptr }
	hr, _, _ := ole32.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&clsid)), 0, 4, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&m)))
	if hr != 0 {
		return show(map[string]any{"api": "ActivateApplication", "step": "create", "hresult": fmt.Sprintf("0x%08X", uint32(hr))})
	}
	var pid uint32
	hr, _, _ = syscallN(m.vtbl[3], uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(id)), 0, 0, uintptr(unsafe.Pointer(&pid)))
	owner := "unknown"
	if ps, err := processes(); err == nil && pid != 0 {
		if me, err := mySID(); err == nil && ps[pid].SID != "" {
			owner = map[bool]string{true: "caller", false: "someone else"}[ps[pid].SID == me]
		}
	}
	return show(map[string]any{"api": "ActivateApplication", "step": "activate", "hresult": fmt.Sprintf("0x%08X", uint32(hr)), "returned_process": pid != 0, "process_owner": owner})
}

func baseline(args []string) error {
	f := flag.NewFlagSet("baseline", flag.ExitOnError)
	name, out := f.String("name", "claude.exe", "process name"), f.String("out", "", "file")
	f.Parse(args)
	ps, err := processes()
	if err != nil {
		return err
	}
	ids := []judge.Ident{}
	for _, p := range ps {
		if strings.EqualFold(p.Name, *name) {
			ids = append(ids, judge.Ident{PID: p.PID, Created: p.Created})
		}
	}
	h, _, _ := getForegroundWindow.Call()
	return save(*out, before{ids, uint64(h)})
}

// before is the state just before the request. Front tells A's window that was
// already there from one that the request brought up.
type before struct {
	Processes []judge.Ident
	Front     uint64
}

type window struct {
	h       uintptr
	pid     uint32
	big     bool
	visible bool
}

func describe(h uintptr) window {
	w := window{h: h}
	getThreadPID.Call(h, uintptr(unsafe.Pointer(&w.pid)))
	v, _, _ := isWindowVisible.Call(h)
	owner, _, _ := getWindow.Call(h, 4) // GW_OWNER: dialogs and menus have one
	var r struct{ l, t, r, b int32 }
	getWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	w.visible = v != 0
	w.big = owner == 0 && r.r-r.l >= 400 && r.b-r.t >= 300
	return w
}

func windowsOf(match func(uint32) bool) []window {
	var out []window
	cb := windows.NewCallback(func(h, _ uintptr) uintptr {
		if w := describe(h); w.visible && match(w.pid) {
			out = append(out, w)
		}
		return 1
	})
	enumWindows.Call(cb, 0)
	return out
}

type observer struct {
	b, me   string
	records []record
	plain   bool   // the lab's own test window: no package or publisher expected
	exe     string // classic install: file whose publisher the caller has verified
}

func (o observer) sample(h uintptr) (judge.Sample, process) {
	var s judge.Sample
	s.Owner, s.Session, s.Signature, s.Package, s.Main = judge.UnknownOwner, judge.Unknown, judge.Unknown, judge.Unknown, judge.Unknown
	if h == 0 {
		return s, process{}
	}
	w := describe(h)
	ps, err := processes()
	p, ok := ps[w.pid]
	if err != nil || !ok {
		return s, process{}
	}
	s.Seen, s.Window, s.PID, s.Created = true, uint64(h), p.PID, p.Created
	switch p.SID {
	case "":
	case o.b:
		s.Owner = judge.B
	case o.me:
		s.Owner = judge.A
	default:
		s.Owner = judge.Other
	}
	s.Session = tri(p.Session == session())
	s.Main = tri(w.visible && w.big)
	if o.plain {
		s.Signature = tri(strings.EqualFold(p.Name, "nwlab.exe"))
		s.Package = s.Signature
		return s, p
	}
	// An installed package runs only from its signed, system-protected folder,
	// so a matching full name also carries the publisher.
	pkg, err := packageName(p.PID)
	image := imagePath(p.PID)
	if err != nil {
		for _, r := range o.records {
			if r.PID == p.PID && r.Created == p.Created && r.SID == p.SID {
				pkg, image, err = r.Package, r.Image, nil
			}
		}
	}
	if err == nil && o.exe != "" {
		// A's own copy has another path, so it stays unknown and is not waved off.
		switch {
		case pkg == "" && strings.EqualFold(image, o.exe):
			s.Package, s.Signature = judge.Yes, judge.Yes
		case !strings.EqualFold(p.Name, "claude.exe"):
			s.Package, s.Signature = judge.No, judge.No
		}
	} else if err == nil {
		ok := strings.HasPrefix(pkg, "Claude_") && strings.HasSuffix(pkg, "_pzs8sxrjxfjjc")
		s.Package, s.Signature = tri(ok), tri(ok)
	}
	return s, p
}

func tri(b bool) judge.Tri {
	if b {
		return judge.Yes
	}
	return judge.No
}

type look struct {
	Seen           bool        `json:"seen"`
	Owner          judge.Owner `json:"owner"`
	SameSession    judge.Tri   `json:"same_session"`
	Package        judge.Tri   `json:"official_package"`
	Main           judge.Tri   `json:"main_window"`
	CreationKnown  bool        `json:"creation_time_known"`
	OpenableByA    bool        `json:"process_openable_by_A"`
	BroughtToFront judge.Tri   `json:"brought_to_front"`
	Front          string      `json:"front_program"`
}

func observeFlags(name string, args []string) (*observer, before, bool, time.Duration, string, judge.Tri, judge.Tri, string, error) {
	f := flag.NewFlagSet(name, flag.ExitOnError)
	b := f.String("b", os.Getenv("HAVEN_LAB_B"), "SID of B, kept local")
	base := f.String("baseline", "", "file from baseline")
	rec := f.String("attest", "", "file from B")
	proc := f.String("name", "claude.exe", "process name")
	plain := f.Bool("plain", false, "the lab's own window")
	exe := f.String("exe", "", "classic install: verified program file")
	wait := f.Duration("wait", 30*time.Second, "how long to look")
	typed := f.String("typed", "unknown", "typing check: yes, no, unknown")
	switched := f.String("switched", "unknown", "A left their desktop: yes, no, unknown")
	f.Parse(args)
	me, err := mySID()
	if err != nil || *b == "" || *b == me {
		return nil, before{}, false, 0, "", "", "", "", errors.New("needs the SID of B, different from the current user")
	}
	o := &observer{b: *b, me: me, plain: *plain, exe: *exe}
	if *rec != "" {
		if raw, err := os.ReadFile(*rec); err == nil {
			json.Unmarshal(raw, &o.records)
		}
	}
	var was before
	raw, err := os.ReadFile(*base)
	known := err == nil && json.Unmarshal(raw, &was) == nil
	return o, was, known, *wait, *proc, judge.Tri(*typed), judge.Tri(*switched), *rec, nil
}

// observe is for the unattended run: it looks only at windows of one program
// and asks Windows to bring the chosen one forward, as a click would.
func observe(args []string) error {
	o, was, known, wait, name, typed, switched, _, err := observeFlags("observe", args)
	if err != nil {
		return err
	}
	var first judge.Sample
	var p process
	counts := map[string]int{}
	for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		ps, err := processes()
		if err != nil {
			return err
		}
		counts = map[string]int{}
		for _, q := range ps {
			if strings.EqualFold(q.Name, name) {
				counts[map[string]string{o.b: "B", o.me: "A"}[q.SID]]++
			}
		}
		ws := windowsOf(func(pid uint32) bool { return strings.EqualFold(ps[pid].Name, name) })
		for _, w := range ws {
			if s, q := o.sample(w.h); s.Main == judge.Yes && s.Owner == judge.B {
				first, p = s, q
			}
		}
		// A's window counts only if it came to the front by itself.
		if h, _, _ := getForegroundWindow.Call(); !first.Seen && known && uint64(h) != was.Front {
			if s, q := o.sample(h); s.Owner == judge.A && strings.EqualFold(q.Name, name) {
				first, p = s, q
			}
		}
		if first.Seen && first.Owner == judge.B {
			break
		}
	}
	return o.finish(first, p, was, known, typed, switched, counts)
}

// front is for a person: click the window during the countdown.
func front(args []string) error {
	o, was, known, wait, _, typed, switched, _, err := observeFlags("front", args)
	if err != nil {
		return err
	}
	for t := wait; t > 0; t -= time.Second {
		fmt.Fprintf(os.Stderr, "\r请点选目标窗口，%2d 秒后采样 ", int(t/time.Second))
		time.Sleep(time.Second)
	}
	h, _, _ := getForegroundWindow.Call()
	s, p := o.sample(h)
	return o.finish(s, p, was, known, typed, switched, nil)
}

func (o observer) finish(first judge.Sample, p process, was before, known bool, typed, switched judge.Tri, counts map[string]int) error {
	l := look{Seen: first.Seen, Owner: first.Owner, SameSession: first.Session, Package: first.Package, Main: first.Main, CreationKnown: first.Created != 0, BroughtToFront: judge.Unknown}
	after := judge.Sample{}
	if first.Seen {
		if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.PID); err == nil {
			windows.CloseHandle(h)
			l.OpenableByA = true
		}
		if counts != nil {
			setForegroundWindow.Call(uintptr(first.Window))
			time.Sleep(time.Second)
			if h, _, _ := getForegroundWindow.Call(); h != uintptr(first.Window) {
				click(uintptr(first.Window), 0.5, 0.03)
			}
		} else {
			fmt.Fprintln(os.Stderr, "\n请在该窗口输入一小段虚构文字后删除，10 秒后复查")
			time.Sleep(10 * time.Second)
		}
		h, _, _ := getForegroundWindow.Call()
		l.BroughtToFront = tri(h == uintptr(first.Window))
		var q process
		after, q = o.sample(h)
		l.Front = strings.ToLower(q.Name)
	}
	r := judge.Decide(judge.Input{Requested: true, Switched: switched, Mirrored: judge.No, Before: was.Processes, BeforeKnown: known, First: first, After: after, Operable: typed})
	return show(map[string]any{"look": l, "processes_A": counts["A"], "processes_B": counts["B"], "processes_other": counts[""], "result": r})
}

func testWindow(args []string) error {
	f := flag.NewFlagSet("window", flag.ExitOnError)
	out := f.String("out", "", "file that receives the typed text")
	life := f.Duration("life", 40*time.Second, "close after this time")
	f.Parse(args)
	return runTestWindow(filepath.Clean(*out), *life)
}

// click presses the left button inside a window, as A would.
func click(h uintptr, fx, fy float64) {
	var r struct{ l, t, r, b int32 }
	getWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	x, y := r.l+int32(fx*float64(r.r-r.l)), r.t+int32(fy*float64(r.b-r.t))
	user32.NewProc("SetCursorPos").Call(uintptr(x), uintptr(y))
	press := user32.NewProc("mouse_event")
	press.Call(2, 0, 0, 0, 0)
	press.Call(4, 0, 0, 0, 0)
	time.Sleep(time.Second)
}

// clickB clicks in B's main window and says whose window is in front after it.
func clickB(args []string) error {
	f := flag.NewFlagSet("click", flag.ExitOnError)
	b, name := f.String("b", os.Getenv("HAVEN_LAB_B"), "SID of B"), f.String("name", "claude.exe", "process name")
	x, y := f.Float64("x", 0.5, "across"), f.Float64("y", 0.03, "down")
	f.Parse(args)
	me, err := mySID()
	if err != nil {
		return err
	}
	ps, err := processes()
	if err != nil {
		return err
	}
	ws := windowsOf(func(pid uint32) bool { return ps[pid].SID == *b && strings.EqualFold(ps[pid].Name, *name) })
	for _, w := range ws {
		if !w.big {
			continue
		}
		setForegroundWindow.Call(w.h)
		click(w.h, *x, *y)
		h, _, _ := getForegroundWindow.Call()
		_, q := observer{b: *b, me: me}.sample(h)
		return show(map[string]any{"clicked": true, "target_in_front": h == w.h, "front_program": strings.ToLower(q.Name), "front_owner_is_B": q.SID == *b})
	}
	return show(map[string]any{"clicked": false})
}
