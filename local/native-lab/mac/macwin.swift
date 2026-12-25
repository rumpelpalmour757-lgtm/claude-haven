// macOS side of the native window experiment.
//   macwin look <uid of B> <name>    read-only: who owns this program's windows
//   macwin window <seconds> <file>   plain native window, records typed text
//   macwin new <app path>            ask for a new instance (public API)
// Prints no user name, UID, PID, path or window title.
import AppKit

func owner(_ pid: pid_t) -> uid_t? {
    var info = proc_bsdshortinfo()
    let n = Int32(MemoryLayout<proc_bsdshortinfo>.size)
    return proc_pidinfo(pid, PROC_PIDT_SHORTBSDINFO, 0, &info, n) == n ? info.pbsi_uid : nil
}

func label(_ uid: uid_t?, _ b: uid_t) -> String {
    guard let uid else { return "unknown" }
    return uid == b ? "B" : uid == getuid() ? "A" : "other"
}

func look(_ b: uid_t, _ name: String) {
    let all = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
    var windows: [[String: Any]] = []
    for w in all where w[kCGWindowOwnerName as String] as? String == name {
        guard let pid = w[kCGWindowOwnerPID as String] as? pid_t, w[kCGWindowLayer as String] as? Int == 0,
              let box = w[kCGWindowBounds as String] as? [String: Double] else { continue }
        windows.append(["owner": label(owner(pid), b), "main_size": (box["Width"] ?? 0) >= 400 && (box["Height"] ?? 0) >= 300])
    }
    let front = NSWorkspace.shared.frontmostApplication
    let known = NSWorkspace.shared.runningApplications.filter { $0.localizedName == name }.map { label(owner($0.processIdentifier), b) }
    var count = ["A": 0, "B": 0, "other": 0, "unknown": 0]
    var pids = [pid_t](repeating: 0, count: 8192)
    let n = proc_listallpids(&pids, Int32(pids.count * MemoryLayout<pid_t>.size))
    for pid in pids.prefix(Int(max(n, 0))) {
        var buf = [CChar](repeating: 0, count: 256)
        if proc_name(pid, &buf, 256) > 0, String(cString: buf) == name { count[label(owner(pid), b)]! += 1 }
    }
    let out: [String: Any] = ["windows": windows, "processes": count, "launchservices_sees": known,
        "front_is_target": front?.localizedName == name, "front_owner": front.map { label(owner($0.processIdentifier), b) } ?? "none"]
    print(String(data: try! JSONSerialization.data(withJSONObject: out, options: .sortedKeys), encoding: .utf8)!)
}

func window(_ seconds: Double, _ file: String) {
    let app = NSApplication.shared
    app.setActivationPolicy(.regular)
    let w = NSWindow(contentRect: NSRect(x: 200, y: 200, width: 640, height: 420), styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
    let text = NSTextView(frame: NSRect(x: 0, y: 0, width: 640, height: 420))
    w.title = "Haven lab test window"
    w.contentView = text
    w.makeKeyAndOrderFront(nil)
    w.makeFirstResponder(text)
    app.activate(ignoringOtherApps: true)
    Timer.scheduledTimer(withTimeInterval: 0.3, repeats: true) { _ in try? text.string.write(toFile: file, atomically: false, encoding: .utf8) }
    Timer.scheduledTimer(withTimeInterval: seconds, repeats: false) { _ in exit(0) }
    app.run()
}

let a = CommandLine.arguments
switch a.count > 1 ? a[1] : "" {
case "look" where a.count == 4: look(uid_t(a[2])!, a[3])
case "window" where a.count == 4: window(Double(a[2])!, a[3])
case "new" where a.count == 3:
    let c = NSWorkspace.OpenConfiguration()
    c.createsNewApplicationInstance = true
    NSWorkspace.shared.openApplication(at: URL(fileURLWithPath: a[2]), configuration: c) { app, error in
        print("{\"accepted\":\(app != nil && error == nil)}")
        exit(0)
    }
    RunLoop.main.run(until: Date(timeIntervalSinceNow: 30))
default: FileHandle.standardError.write("usage: macwin look|window|new\n".data(using: .utf8)!); exit(2)
}
