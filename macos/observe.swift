// Read-only window ownership observer for macOS. Prints roles only:
// no user names, UIDs, window titles or full paths.
//   observe --b <short name> --delay 5 --repeat 3      (click the window during the delay)
import AppKit
import Security

var opt: [String: String] = [:]
var it = CommandLine.arguments.dropFirst().makeIterator()
while let k = it.next() { opt[k] = it.next() ?? "" }
func uidOf(_ n: String) -> uid_t? { getpwnam(n)?.pointee.pw_uid }
let aUid: uid_t = opt["--a"].flatMap(uidOf) ?? getuid()
let bUid: uid_t? = opt["--b"].flatMap(uidOf)
func role(_ u: uid_t?) -> String { guard let u = u else { return "unknown" }; return u == aUid ? "A" : (u == bUid ? "B" : "other") }

func kinfo(_ pid: pid_t) -> (euid: uid_t, ruid: uid_t, start: Double)? {
  var mib = [CTL_KERN, KERN_PROC, KERN_PROC_PID, pid]; var k = kinfo_proc(); var n = MemoryLayout<kinfo_proc>.stride
  guard sysctl(&mib, 4, &k, &n, nil, 0) == 0, n > 0 else { return nil }
  let t = k.kp_proc.p_un.__p_starttime
  return (k.kp_eproc.e_ucred.cr_uid, k.kp_eproc.e_pcred.p_ruid, Double(t.tv_sec) + Double(t.tv_usec) / 1e6)
}
func path(_ pid: pid_t) -> String? { var b = [CChar](repeating: 0, count: 4096); return proc_pidpath(pid, &b, 4096) > 0 ? String(cString: b) : nil }
func run(_ exe: String, _ a: [String]) -> String {
  let p = Process(); p.executableURL = URL(fileURLWithPath: exe); p.arguments = a; let o = Pipe(); p.standardOutput = o; p.standardError = FileHandle.nullDevice
  guard (try? p.run()) != nil else { return "" }
  let d = o.fileHandleForReading.readDataToEndOfFile(); p.waitUntilExit(); return String(decoding: d, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
}
func identity(_ pid: pid_t) -> [String: Any] {
  var r: [String: Any] = ["official": false, "signature": "unreadable"]
  if let p = path(pid) { r["file"] = (p as NSString).lastPathComponent; r["isProbe"] = p == opt["--probe"] }
  var c: SecCode?
  guard SecCodeCopyGuestWithAttributes(nil, [kSecGuestAttributePid: pid] as CFDictionary, [], &c) == errSecSuccess, let code = c else { return r }
  r["signature"] = SecCodeCheckValidity(code, [], nil) == errSecSuccess ? "valid" : "invalid"
  // Anthropic's Developer ID, anchored to Apple.
  var q: SecRequirement?
  SecRequirementCreateWithString("anchor apple generic and identifier \"com.anthropic.claudefordesktop\" and certificate leaf[subject.OU] = \"Q6L2SF6YDW\"" as CFString, [], &q)
  if let q = q { r["official"] = SecCodeCheckValidity(code, [], q) == errSecSuccess }
  return r
}
struct W { let pid: pid_t; let id: Int; let w: Int; let h: Int; let x: Int; let y: Int }
func windows(all: Bool = false) -> [W] {
  let l = CGWindowListCopyWindowInfo(all ? [.optionAll] : [.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
  return l.compactMap { d in
    guard (d[kCGWindowLayer as String] as? Int) == 0, let p = d[kCGWindowOwnerPID as String] as? Int, (d[kCGWindowAlpha as String] as? Double ?? 1) > 0,
      let b = d[kCGWindowBounds as String] as? [String: Any], let w = b["Width"] as? Double, let h = b["Height"] as? Double, w > 1, h > 1 else { return nil }
    return W(pid: pid_t(p), id: d[kCGWindowNumber as String] as? Int ?? 0, w: Int(w), h: Int(h), x: Int(b["X"] as? Double ?? 0), y: Int(b["Y"] as? Double ?? 0)) }
}
func iso(_ t: Double) -> String { let f = ISO8601DateFormatter(); f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]; return f.string(from: Date(timeIntervalSince1970: t)) }
func consoleRole() -> String { let d = CGSessionCopyCurrentDictionary() as? [String: Any]; return role((d?["kCGSSessionUserIDKey"] as? NSNumber)?.uint32Value) }

func observe() -> [String: Any] {
  // Sample first. Anything slow comes afterwards.
  let front = NSWorkspace.shared.frontmostApplication?.processIdentifier; let top = windows().first; let now = Date().timeIntervalSince1970
  var r: [String: Any] = ["at": iso(now), "sessionUser": consoleRole()]
  guard let t = top else { r["verdict"] = "NO_WINDOW"; r["frontRole"] = role(front.flatMap { kinfo($0)?.euid }); return r }
  let k = kinfo(t.pid); let ps = run("/bin/ps", ["-o", "uid=", "-p", "\(t.pid)"]); let psRole = role(uid_t(ps))
  let k2 = kinfo(t.pid); let rl = role(k?.euid)
  r["pid"] = Int(t.pid); r["windowId"] = t.id; r["size"] = "\(t.w)x\(t.h)"; r["started"] = k.map { iso($0.start) }; r["startedPs"] = run("/bin/ps", ["-o", "lstart=", "-p", "\(t.pid)"])
  r["roleEffective"] = rl; r["roleReal"] = role(k?.ruid); r["rolePs"] = psRole; r["frontAppSamePid"] = front == t.pid; r["frontRole"] = role(front.flatMap { kinfo($0)?.euid }); r["app"] = identity(t.pid)
  r["verdict"] = k == nil || k2 == nil || k!.start != k2!.start ? "UNCLEAR_PROCESS_CHANGED" : front != t.pid ? "UNCLEAR_FRONT_MISMATCH" : (rl != psRole || rl == "unknown" || k!.euid != k!.ruid) ? "UNCLEAR_DISAGREE" : "OWNER_\(rl)"
  return r
}
func list(_ p: String) -> [[String: Any]] {
  let ws = windows(), wa = windows(all: true); var pids = [pid_t](repeating: 0, count: 8192); let n = Int(proc_listallpids(&pids, Int32(pids.count * 4)))
  return pids.prefix(max(0, n)).filter { path($0) == p }.map { q in ["pid": Int(q), "role": role(kinfo(q)?.euid), "started": kinfo(q).map { iso($0.start) } ?? "", "visibleWindows": ws.filter { $0.pid == q }.count, "allWindows": wa.filter { $0.pid == q }.count] }
}
var out: Any
if let p = opt["--list"] { out = list(p) }
else if let c = opt["--click"], let pid = pid_t(c) {
  if let w = windows().first(where: { $0.pid == pid }) {
    // Title bar, right of the buttons.
    let pt = CGPoint(x: w.x + w.w / 2, y: w.y + 12)
    for t in [CGEventType.leftMouseDown, .leftMouseUp] { CGEvent(mouseEventSource: nil, mouseType: t, mouseCursorPosition: pt, mouseButton: .left)?.post(tap: .cghidEventTap); usleep(60000) }
    out = true
  } else { out = false }
} else {
  var a: [[String: Any]] = []; for _ in 0..<(Int(opt["--repeat"] ?? "1") ?? 1) { if let d = opt["--delay"], let s = UInt32(d) { sleep(s) }; a.append(observe()) }; out = a
}
print(String(decoding: try! JSONSerialization.data(withJSONObject: out, options: [.sortedKeys, .fragmentsAllowed]), as: UTF8.self))
