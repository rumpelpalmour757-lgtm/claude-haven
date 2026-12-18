import AppKit
import CryptoKit
import SystemExtensions
import SystemConfiguration
import NetworkExtension

import Darwin

private enum DirectoryProbe {
    // Only used for pairing and enrollment. The extension itself must keep
    // the enrolled identities when an ordinary fast user switch occurs.
    private static func onConsole() -> Bool {
        var console = uid_t.max
        guard SCDynamicStoreCopyConsoleUser(nil, &console, nil) != nil else { return false }
        return havenConsoleMatch(getuid(), geteuid(), console)
    }
    static func code(_ p: Policy) -> String {
        let text = "HavenPair.2/\(p.work)/\(p.workUUID.uuidString)/\(p.owner)/\(p.ownerUUID.uuidString)"
        return SHA256.hash(data:Data(text.utf8)).prefix(6).map { String(format:"%02X",UInt32($0)) }.joined()
    }
    static func verified(_ input: String, admin: Bool) -> Policy? {
        guard onConsole(), admin == havenAdminSession() else { return nil }
        let parts = input.components(separatedBy:"#")
        guard parts.count == (admin ? 2 : 1), let name = parts.first, !name.isEmpty,
              !name.contains("/"), !name.unicodeScalars.contains(where:{CharacterSet.controlCharacters.contains($0)}) else { return nil }
        var other: UInt32 = 0
        let ok = name.withCString { buf in
            if admin { return havenAdminPair(buf,&other) }
            return havenWorkPair(buf,&other)
        }
        let work = admin ? other : getuid(), owner = admin ? getuid() : other
        guard ok, let w = local(admin ? name : NSUserName(),work),
              let o = local(admin ? NSUserName() : name,owner),
              let policy = Policy(work:work,owner:owner,workUUID:w,ownerUUID:o), policy.bound(true), onConsole() else { return nil }
        if admin && parts[1].uppercased() != code(policy) { return nil }
        return policy
    }
    private static func local(_ name: String, _ id: UInt32) -> UUID? {
        guard !name.contains("/"), !name.contains("\n") else { return nil }
        let c = Process(), pipe = Pipe()
        c.executableURL = URL(fileURLWithPath:"/usr/bin/dscl")
        c.arguments = [".","-read","/Users/"+name,"UniqueID","GeneratedUID"]
        c.environment = ["PATH":"/usr/bin:/bin:/usr/sbin:/sbin","LC_ALL":"C"]
        c.standardOutput = pipe
        c.standardError = FileHandle.nullDevice
        let exited = DispatchSemaphore(value:0)
        c.terminationHandler = { _ in _ = exited.signal() }
        do { try c.run() } catch { return nil }
        guard exited.wait(timeout:.now() + 3) == .success else {
            if c.isRunning { c.terminate() }
            return nil
        }
        // Avoid waiting for EOF on an inherited pipe. Accept only a small,
        // complete local directory record after this child has exited.
        let fd = pipe.fileHandleForReading.fileDescriptor
        let flags = fcntl(fd,F_GETFL)
        guard flags >= 0, fcntl(fd,F_SETFL,flags | O_NONBLOCK) == 0 else { return nil }
        var buffer = [UInt8](repeating:0,count:2048)
        let n = buffer.withUnsafeMutableBytes { Darwin.read(fd,$0.baseAddress!,$0.count) }
        guard n > 0, n < buffer.count else { return nil }
        let lines = String(decoding:buffer.prefix(n),as:UTF8.self).split(separator:"\n").map(String.init)
        let prefix = "GeneratedUID: "
        guard c.terminationStatus == 0, lines.count == 2,
              lines.contains("UniqueID: \(id)"),
              let identity = lines.first(where: { $0.hasPrefix(prefix) }) else { return nil }
        return UUID(uuidString:String(identity.dropFirst(prefix.count)))
    }
}

@main
final class Host: NSObject, NSApplicationDelegate, OSSystemExtensionRequestDelegate {
    private let manager = NEFilterManager.shared()
    private let extID = (Bundle.main.bundleIdentifier ?? "") + ".data"
    private let window = NSWindow(contentRect: NSRect(x:0,y:0,width:650,height:522),
                                  styleMask: [.titled,.closable,.miniaturizable],
                                  backing: .buffered, defer: false)
    private let state = NSTextField(wrappingLabelWithString:"")
    private let note = NSTextField(wrappingLabelWithString:"")
    private let primary = NSTextField()
    private var admin = false
    private var stage: UUID?
    private var deadline = DispatchTime.now()
    private var continuousDeadline = ContinuousClock().now
    private var sessionEpoch = UUID()
    private var observers: [NSObjectProtocol] = []
    private var changed = false
    private var uncertainWrite = false
    private let instruction = NSTextField(wrappingLabelWithString:"")
    private let runtimeEvidence = NSTextField(wrappingLabelWithString:"扩展身份自检未独立核实  ·  实际流量未验证  ·  不可依赖此状态判断断网")
    private let workers = DispatchSemaphore(value:4)
    private var stopWaiting: NSButton?
    private var target: Policy?
    private var pending: OSSystemExtensionRequest?
    private var controls: [NSButton] = []
    private var busy = false
    private enum Job: Equatable { case query, activate, verifyActivation, remove }
    private var current = Job.query
    static func main() {
        let app = NSApplication.shared
        app.setActivationPolicy(.regular)
        let delegate = Host()
        app.delegate = delegate
        withExtendedLifetime(delegate) { app.run() }
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        window.title = "Haven Local 0.5.0 修订 2   /   Mac 账户联网控制"
        window.isReleasedWhenClosed = false
        guard let body = window.contentView else { return }
        func row(_ label: NSTextField, _ y: Int, _ h: Int, _ size: CGFloat, _ bold: Bool = false) {
            label.frame = NSRect(x:28,y:CGFloat(y),width:594,height:CGFloat(h))
            label.font = .systemFont(ofSize:size,weight:bold ? .semibold:.regular)
            label.isSelectable = true
            body.addSubview(label)
        }
        row(NSTextField(labelWithString:"账户网络限制 · 仅限测试"),463,31,21,true)
        row(instruction,400,57,14)
        instruction.stringValue = "正在核验当前会话。"
        row(primary,358,30,14)
        let buttons: [(String, Selector)] = [
          ("检查状态", #selector(refresh)),
          (admin ? "申请限制" : "生成核对码", #selector(enable)),
          ("撤回并移除", #selector(remove))
        ]
        for (i,pair) in buttons.enumerated() {
            let b = NSButton(title:pair.0,target:self,action:pair.1)
            b.frame = NSRect(x:CGFloat(23+i*199),y:302,width:191,height:36)
            body.addSubview(b)
            controls.append(b)
        }
        controls[2].isEnabled = admin
        let stop = NSButton(title:"停止等待",target:self,action:#selector(abandon))
        stop.frame = NSRect(x:430,y:262,width:190,height:34)
        stop.isEnabled = false
        body.addSubview(stop)
        stopWaiting = stop
        runtimeEvidence.textColor = .systemRed
        row(runtimeEvidence,212,46,13,true)
        row(state,138,73,13,true)
        note.textColor = .secondaryLabelColor
        row(note,64,72,13)
        row(NSTextField(wrappingLabelWithString:"不保证切断存量连接、系统代发请求或独立 DNS。先测旧会话，再注销并重登工作账户复测。删除账户前务必先撤回。"),12,54,13)
        let center = NSWorkspace.shared.notificationCenter
        for event in [NSWorkspace.sessionDidResignActiveNotification, NSWorkspace.willSleepNotification,
                      NSWorkspace.didWakeNotification] {
            observers.append(center.addObserver(forName:event,object:nil,queue:.main) { [weak self] _ in
                self?.sessionChanged()
            })
        }
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps:true)
        refresh()
    }
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }
    func applicationWillTerminate(_ notification: Notification) {
        let center = NSWorkspace.shared.notificationCenter
        for token in observers { center.removeObserver(token) }
        observers.removeAll()
    }
    private func sessionChanged() {
        sessionEpoch = UUID()
        primary.stringValue = ""
        // Never change the OS configuration on switch or wake. Only invalidate
        // this window's stale confirmation and callbacks.
        if busy {
            problem("用户会话或睡眠状态有变，停止本次等待。请重新核实。")
        } else {
            state.stringValue = "用户会话或睡眠状态有变，请重新检查状态。"
        }
    }
    private func approved(_ title: String, _ details: String) -> Bool {
        let epoch = sessionEpoch
        let expires = ContinuousClock().now.advanced(by: .seconds(120))
        let alert = NSAlert()
        alert.messageText = title
        alert.informativeText = details + "\n输入 CONFIRM 继续，如 macOS 要求授权，请核对系统提示。"
        let field = NSTextField(frame:NSRect(x:0,y:0,width:300,height:26))
        alert.accessoryView = field
        alert.addButton(withTitle:"取消")
        alert.addButton(withTitle:"继续")
        alert.window.initialFirstResponder = field
        guard alert.runModal() == .alertSecondButtonReturn, field.stringValue == "CONFIRM" else { return false }
        return admin && epoch == sessionEpoch && ContinuousClock().now < expires
    }

    // Every stage owns its own token and timeout. Invalidating a stage only
    // stops the local continuation. The system can still finish submitted work.
    private func ui(_ working: Bool) {
        busy = working
        for button in controls { button.isEnabled = !working }
        controls[1].isEnabled = !working && !uncertainWrite
        controls[2].isEnabled = !working && admin
        primary.isEnabled = !working
        stopWaiting?.isEnabled = working && stage != nil
    }
    private func begin(_ label: String, seconds: Int, writing: Bool = false) -> UUID {
        let token = UUID()
        stage = token
        // Keep the write marker until the entire sequence (including the
        // independent read-back) succeeds, even across read-only stages.
        changed = changed || writing
        continuousDeadline = ContinuousClock().now.advanced(by:.seconds(seconds))
        deadline = .now() + .seconds(seconds)
        note.stringValue = label
        ui(true)
        DispatchQueue.main.asyncAfter(deadline:deadline) { [weak self] in
            guard let self = self, self.stage == token else { return }
            self.abandon()
        }
        return token
    }
    private func consume(_ token: UUID) -> Bool {
        guard stage == token else { return false }
        guard DispatchTime.now() < deadline, ContinuousClock().now < continuousDeadline else { abandon(); return false }
        stage = nil
        pending = nil
        stopWaiting?.isEnabled = false
        return true
    }
    private func finish(_ message: String) {
        stage = nil
        pending = nil
        target = nil
        changed = false
        note.stringValue = message + (uncertainWrite ? " 前次请求结果不确定，暂停新增。请核实系统设置后重开管理端。" : "")
        ui(false)
    }
    private func problem(_ message: String, _ error: Error? = nil) {
        if changed { uncertainWrite = true }
        state.stringValue = "状态待核实。请暂停使用，核实配置和账户后再决定是否撤回。"
        if let e = error as NSError? { finish(message + "  (\(e.code))") }
        else { finish(message) }
    }
    @objc private func abandon() {
        guard stage != nil else { return }
        problem("超时或已停止等待。已提交的请求仍可能完成，请刷新核对。")
    }

    // Never perform membership calls, file checks or dscl on the UI queue.
    private func check<T>(_ label: String, _ work: @escaping () -> T, _ then: @escaping (T) -> Void) {
        guard workers.wait(timeout:.now()) == .success else {
            problem("目录服务尚未响应，已停止新检查。"); return
        }
        let token = begin(label,seconds:10)
        let capacity = workers
        DispatchQueue.global(qos:.userInitiated).async {
            let value = work()
            capacity.signal()
            DispatchQueue.main.async {
                guard self.consume(token) else { return }
                then(value)
            }
        }
    }
    private func load(_ then: @escaping () -> Void) {
        let token = begin("正在读取本应用的系统配置…",seconds:15)
        manager.loadFromPreferences { error in
            DispatchQueue.main.async {
                guard self.consume(token) else { return }
                if let error = error { self.problem("无法读取本应用的过滤配置。",error);return }
                then()
            }
        }
    }
    private var policy: Policy? { Policy(config:manager.providerConfiguration,provider:extID) }
    @objc private func refresh() {
        guard !busy else { return }
        state.stringValue = "正在核对…"
        check("核对本次登录身份…",{ havenAdminSession() }) { authorized in
            self.admin = authorized
            self.instruction.stringValue = authorized
                ? "管理员 UID \(getuid())。请先关闭工作应用。\n核实工作短名和核对码。撤回时无需原工作账户。"
                : "普通用户或管理员权限未确认 · UID \(getuid())。\n仅可检查和生成核对码。若需救援，请由本地管理员登录。"
            self.primary.placeholderString = authorized ? "工作短名#12位核对码" : "主账户管理员短名"
            self.controls[1].title = authorized ? "申请限制" : "生成核对码"
            self.load {
                let wasEnabled = self.manager.isEnabled
                let enabled = wasEnabled ? "配置开关已打开" : "配置开关已关闭"
                guard let p = self.policy else {
                    self.state.stringValue = self.manager.providerConfiguration == nil && !self.manager.isEnabled
                        ? "没有启用的账户配置。" : "旧版、未知或异常配置，不能依赖。请核实撤回。"
                    self.submit(.query)
                    return
                }
                self.check("在管理端核对两个账户的身份…",{ p.bound(true) }) { matched in
                    self.state.stringValue = matched && self.policy == p && self.manager.isEnabled == wasEnabled
                        ? "\(enabled) · 工作 UID \(p.work)，主账户 UID \(p.owner)"
                        : "身份或权限发生变化、目录不可用或配置有变。不能依赖。请撤回。"
                    self.submit(.query)
                }
            }
        }
    }
    private func probeTarget(_ then: @escaping (Policy) -> Void) {
        let input = primary.stringValue
        let elevated = admin
        check("核对当前账户、样本、目录权限及双方身份…",{
            DirectoryProbe.verified(input,admin:elevated)
        }) { next in
            guard let p = next, input == self.primary.stringValue,
                  self.target == nil || self.target == p else {
                self.problem("请在当前前台会话复核双方身份、权限和输入。检查无附加授权的专用目录及主账户样本。");return
            }
            then(p)
        }
    }
    @objc private func enable() {
        guard !busy, !uncertainWrite else { return }
        guard Bundle.main.bundleURL.path == "/Applications/HavenFilter.app" else {
            problem("请从 /Applications/HavenFilter.app 运行签名宿主。");return
        }
        probeTarget { next in
            if !self.admin {
                self.state.stringValue = "工作 UID \(next.work)    主账户 UID \(next.owner)\n\(NSUserName())#\(DirectoryProbe.code(next))"
                self.finish("此码只供管理员核对。没有提交任何设置。")
                return
            }
            let name = self.primary.stringValue.components(separatedBy:"#")[0]
            guard self.approved("限制工作账户的新连接？",
                "核实工作账户 \(name) (UID \(next.work))，主账户 UID \(next.owner)。核对码只防误选。身份不明时不拦截。退出后配置保留。") else {
                self.finish("已取消。未提交。");return
            }
            self.target = next
            self.load {
                self.probeTarget { _ in
                    guard self.canWrite() else {return}
                    self.submit(.activate)
                }
            }
        }
    }
    private func canWrite() -> Bool {
        guard admin, target != nil, !uncertainWrite else { problem("未核实管理员和目标。");return false }
        if manager.providerConfiguration == nil && !manager.isEnabled { return true }
        if let p = policy, p == target { return true }
        problem("存在其他、旧版或未知配置，拒绝覆盖。请先核实其归属。")
        return false
    }
    private func writeFilter() {
        load {
            self.probeTarget { p in
                guard self.canWrite() else { return }
                let c = NEFilterProviderConfiguration()
                c.filterSockets = true
                c.filterPackets = false
                c.filterDataProviderBundleIdentifier = self.extID
                c.vendorConfiguration = p.fields
                self.manager.localizedDescription = "Haven Local · 工作账户新连接"
                self.manager.providerConfiguration = c
                self.manager.isEnabled = true
                let token = self.begin("正在保存本应用的配置…",seconds:15,writing:true)
                self.manager.saveToPreferences { error in
                    DispatchQueue.main.async {
                        guard self.consume(token) else {return}
                        if let error = error {
                            self.problem("扩展可能已注册，但配置未能保存。请先核对是否需要撤回。",error);return
                        }
                        self.load {
                            guard self.manager.isEnabled, self.policy == p else {
                                self.problem("保存后回读不符，请撤回并复查。");return
                            }
                            self.finish("仅配置已回读，请核对实际连接。")
                            self.refresh()
                        }
                    }
                }
            }
        }
    }

    private var removal: Removal? {
        Removal(config:manager.providerConfiguration,enabled:manager.isEnabled,provider:extID)
    }
    private func authorized(_ then: @escaping () -> Void) {
        check("正在核实管理员会话…",{ havenAdminSession() }) { ok in
            guard ok, self.admin, Bundle.main.bundleURL.path == "/Applications/HavenFilter.app" else {
                self.problem("仅允许已登录管理员从 /Applications 中的原签名管理端撤回。");return
            }
            then()
        }
    }
    @objc private func remove() {
        guard !busy, admin else { return }
        load {
            guard let before = self.removal else {
                self.problem("不认识该配置或状态不一致，未移除。请在系统设置核实本应用的过滤器。");return
            }
            let label: String
            switch before.scope {
            case .missing: label = "无已启用配置，只申请停用本扩展。"
            case .legacy(let work, let owner): label = "旧版工作 UID \(work)，主账户 UID \(owner)。"
            case .current(let p): label = "工作 UID \(p.work)，主账户 UID \(p.owner)。"
            }
            guard self.approved("撤回本应用的网络限制？",label + " 请独立确认原配置。") else {
                self.finish("已取消。");return
            }
            self.authorized {
                self.load {
                    guard self.removal == before else { self.problem("配置已改变，停止撤回。");return }
                    if case .missing = before.scope { self.submit(.remove);return }
                    self.deleteConfiguration()
                }
            }
        }
    }
    private func deleteConfiguration() {
        let token = begin("正在撤回本应用的配置…",seconds:15,writing:true)
        manager.removeFromPreferences { error in
            DispatchQueue.main.async {
                guard self.consume(token) else {return}
                if let error = error { self.problem("配置撤回未完成，未继续卸载。",error);return }
                self.authorized {
                    self.load {
                        guard let r = self.removal, case .missing = r.scope else {
                            self.problem("过滤配置仍在或状态不明，未继续卸载。");return
                        }
                        self.submit(.remove)
                    }
                }
            }
        }
    }

    private func submit(_ job: Job) {
        current = job
        let r: OSSystemExtensionRequest
        switch job {
        case .activate: r = .activationRequest(forExtensionWithIdentifier:extID,queue:.main)
        case .query, .verifyActivation: r = .propertiesRequest(forExtensionWithIdentifier:extID,queue:.main)
        case .remove: r = .deactivationRequest(forExtensionWithIdentifier:extID,queue:.main)
        }
        _ = begin("等待系统扩展响应…",seconds:120,writing:job == .activate || job == .remove)
        pending = r
        r.delegate = self
        OSSystemExtensionManager.shared.submitRequest(r)
    }
    private func take(_ request: OSSystemExtensionRequest) -> Bool {
        guard pending === request, let token = stage else { return false }
        return consume(token)
    }
    func requestNeedsUserApproval(_ request: OSSystemExtensionRequest) {
        guard pending === request else {return}
        note.stringValue = "请在系统设置核实发布者。已提交的请求可能在停止等待后才完成。"
    }
    func request(_ request: OSSystemExtensionRequest,
                 actionForReplacingExtension existing: OSSystemExtensionProperties,
                 withExtension next: OSSystemExtensionProperties) -> OSSystemExtensionRequest.ReplacementAction {
        return .cancel
    }
    func request(_ request: OSSystemExtensionRequest, foundProperties properties: [OSSystemExtensionProperties]) {
        guard (current == .query || current == .verifyActivation), take(request) else {return}
        let matching = properties.filter { $0.bundleIdentifier == extID }
        let expectedBuild = Bundle.main.object(forInfoDictionaryKey:"CFBundleVersion") as? String
        if current == .verifyActivation {
            guard let item = matching.first, let build = expectedBuild, !build.isEmpty,
                  havenRegistrationReady(matching.count == 1, item.bundleVersion == build,
                                         item.isEnabled, item.isAwaitingUserApproval, item.isUninstalling) else {
                problem("未确认唯一且版本一致的已启用扩展，未写入过滤配置。请核实注册情况。")
                return
            }
            writeFilter()
            return
        }
        let status: String
        if matching.isEmpty { status = "未注册" }
        else if matching.count != 1 { status = "多条记录，请核实" }
        else if matching[0].isAwaitingUserApproval { status = "待批准" }
        else if matching[0].isUninstalling { status = "卸载中" }
        else if expectedBuild == nil || matching[0].bundleVersion != expectedBuild {
            status = "版本不一致，不能依赖。"
        } else { status = matching[0].isEnabled ? "已注册且开关打开" : "未启用" }
        state.stringValue += "\n系统扩展    "+status
        finish("只读到配置和注册信息。须在本机核对扩展自检记录及双账户实测。")
    }
    func request(_ request: OSSystemExtensionRequest, didFinishWithResult result: OSSystemExtensionRequest.Result) {
        guard pending === request else { return }
        if current == .query || current == .verifyActivation {
            // Only foundProperties yields query evidence. Keep its independent deadline.
            note.stringValue = "等待系统返回扩展属性。未收到前无法判断状态。"
            return
        }
        guard take(request) else { return }
        guard result == .completed else { problem("系统要求重启。重启后重新核查。");return }
        if current == .activate { submit(.verifyActivation) }
        else { finish("已申请移除。"); refresh() }
    }
    func request(_ request: OSSystemExtensionRequest, didFailWithError error: Error) {
        guard take(request) else {return}
        problem("系统请求未完成，请刷新。未确认实际限制。",error)
    }
}
