import Foundation
import NetworkExtension
import os

// Discard late answers. No positive identity cache, endpoint data, UID or
// connection counters. A stalled directory service cannot grow an unbounded
// queue of workers, and never justifies applying a device-wide drop policy.
private final class CheckResult: @unchecked Sendable {
    private let done = DispatchSemaphore(value:0)
    private let lock = NSLock()
    private var matched = false
    func finish(_ value: Bool) {
        lock.lock()
        matched = value
        lock.unlock()
        done.signal()
    }
    func wait(_ limit: DispatchTime) -> Bool {
        guard done.wait(timeout:limit) == .success else { return false }
        lock.lock()
        defer { lock.unlock() }
        return matched && DispatchTime.now() <= limit
    }
}

final class FilterDataProvider: NEFilterDataProvider {
    private let health = Logger(subsystem:Bundle.main.bundleIdentifier ?? "HavenFilter",category:"FilterHealth")
    private let slots = DispatchSemaphore(value:8)
    private let healthLock = NSLock()
    private var warned = false
    private var current: Policy? {
        guard let id = Bundle.main.bundleIdentifier else { return nil }
        return Policy(config:filterConfiguration,provider:id)
    }

    // Only one degraded event per provider instance, with no per-flow detail.
    private func degraded() {
        healthLock.lock()
        let first = !warned
        warned = true
        healthLock.unlock()
        if first { health.error("Identity or policy unavailable. Do not rely on this filter.") }
    }

    private func fresh(_ p: Policy, until deadline: DispatchTime) -> Bool {
        // A deadline based only on uptime may admit a pre-sleep answer after
        // wake. Bound the same result against elapsed time including sleep.
        let continuous = ContinuousClock().now
        let started = DispatchTime.now()
        guard started < deadline else { return false }
        let nanos = deadline.uptimeNanoseconds - started.uptimeNanoseconds
        guard nanos <= 4_000_000_000 else { return false }
        let expiry = continuous.advanced(by:.nanoseconds(Int64(nanos)))
        guard slots.wait(timeout:deadline) == .success else { return false }
        let result = CheckResult()
        let available = slots
        DispatchQueue.global(qos:.userInitiated).async {
            defer { available.signal() }
            result.finish(DispatchTime.now() <= deadline && p.bound(true))
        }
        return result.wait(deadline) && current == p && ContinuousClock().now < expiry
    }

    override func startFilter(completionHandler: @escaping @Sendable (Error?) -> Void) {
        // The host cannot attest to the provider's sandbox. Run this check in
        // the provider itself. A failed start does not guarantee disconnection.
        guard let p = current, fresh(p,until:.now() + 4) else {
            degraded()
            completionHandler(NSError(domain:"HavenFilter.Identity",code:1,userInfo:nil))
            return
        }
        let settings = NEFilterSettings(rules:[],defaultAction:.filterData)
        apply(settings) { error in
            if let error = error {
                self.degraded()
                completionHandler(error)
                return
            }
            guard self.current == p else {
                self.degraded()
                completionHandler(NSError(domain:"HavenFilter.Identity",code:2,userInfo:nil))
                return
            }
            self.health.notice("Startup identity check and settings completed. Traffic not verified.")
            completionHandler(nil)
        }
    }
    private func origin(_ token: Data?) -> HavenOrigin {
        guard let data = token else { return HavenOrigin(supplied:false,decoded:false,uid:0,real:0) }
        return data.withUnsafeBytes { (raw: UnsafeRawBufferPointer) in
            havenReadToken(raw.baseAddress,raw.count)
        }
    }
    override func handleNewFlow(_ flow: NEFilterFlow) -> NEFilterNewFlowVerdict {
        guard let p = current else { degraded(); return .allow() }
        let app = origin(flow.sourceAppAuditToken)
        let process = origin(flow.sourceProcessAuditToken)
        guard havenDeny(p.work,p.owner,app,process) else { return .allow() }
        guard fresh(p,until:.now() + .milliseconds(400)) else {
            degraded()
            return .allow()
        }
        return .drop()
    }
}

@main
enum Entry {
    static func main() {
        autoreleasepool { NEProvider.startSystemExtensionMode() }
        dispatchMain()
    }
}
