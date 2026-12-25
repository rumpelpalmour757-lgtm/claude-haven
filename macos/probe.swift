// Test window. With --resident it stays alive after its window is closed. SIGUSR1 closes the window.
import AppKit
class D: NSObject, NSApplicationDelegate {
  var w: NSWindow!
  func make() { w = NSWindow(contentRect: NSRect(x: 200 + Int(getpid()) % 200, y: 200, width: 520, height: 320), styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
    w.isReleasedWhenClosed = false; w.title = "probe"; w.contentView = NSTextView(); w.makeKeyAndOrderFront(nil); NSApp.activate(ignoringOtherApps: true) }
  func applicationDidFinishLaunching(_ n: Notification) { make()
    DispatchQueue.main.asyncAfter(deadline: .now() + 2) { let s = "{\"launched\":true,\"screens\":\(NSScreen.screens.count),\"isVisible\":\(self.w.isVisible),\"onScreen\":\(self.w.occlusionState.contains(.visible)),\"onActiveSpace\":\(self.w.isOnActiveSpace),\"active\":\(NSApp.isActive),\"windowNumber\":\(self.w.windowNumber)}"
      try? s.write(toFile: "/tmp/lvprobe-\(getpid()).json", atomically: true, encoding: .utf8) } }
  func applicationShouldHandleReopen(_ s: NSApplication, hasVisibleWindows f: Bool) -> Bool { if !f { w.makeKeyAndOrderFront(nil) }; NSApp.activate(ignoringOtherApps: true); return true }
  func applicationShouldTerminateAfterLastWindowClosed(_ s: NSApplication) -> Bool { false }
}
let d = D(); let app = NSApplication.shared; app.setActivationPolicy(.regular); app.delegate = d
signal(SIGUSR1, SIG_IGN); let s = DispatchSource.makeSignalSource(signal: SIGUSR1, queue: .main); s.setEventHandler { d.w.performClose(nil) }; s.resume()
app.run()
