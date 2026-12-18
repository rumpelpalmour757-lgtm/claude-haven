import Foundation
import NetworkExtension

struct Policy: Equatable {
    let work: UInt32
    let owner: UInt32
    let workUUID: UUID
    let ownerUUID: UUID
    init?(work: UInt32, owner: UInt32, workUUID: UUID, ownerUUID: UUID) {
        guard havenUser(work), havenUser(owner), work != owner, workUUID != ownerUUID else { return nil }
        self.work = work
        self.owner = owner
        self.workUUID = workUUID
        self.ownerUUID = ownerUUID
    }
    init?(config: NEFilterProviderConfiguration?, provider: String) {
        guard let c = config, c.filterDataProviderBundleIdentifier == provider,
              c.filterSockets, !c.filterPackets,
              let fields = c.vendorConfiguration,
              fields.count == 5, fields["format"] as? String == "haven.uid.v2",
              let first = fields["work"] as? String, let second = fields["owner"] as? String,
              let work = UInt32(first), let owner = UInt32(second),
              String(work) == first, String(owner) == second,
              let a = fields["workUUID"] as? String, let b = fields["ownerUUID"] as? String,
              let w = UUID(uuidString:a), let o = UUID(uuidString:b),
              a == w.uuidString, b == o.uuidString else { return nil }
        self.init(work:work,owner:owner,workUUID:w,ownerUUID:o)
    }
    var fields: [String:Any] {
        ["format":"haven.uid.v2","work":String(work),"owner":String(owner),
         "workUUID":workUUID.uuidString,"ownerUUID":ownerUUID.uuidString]
    }
    func bound(_ candidate: Bool) -> Bool {
        guard candidate else { return false }
        let w = workUUID.uuidString.withCString { havenCurrentIdentity(work,$0,false) }
        guard w else { return false }
        let o = ownerUUID.uuidString.withCString { havenCurrentIdentity(owner,$0,true) }
        return havenBound(candidate,w,o)
    }
}

// A removal receipt is compared again after human confirmation. Never treat
// a parse failure as proof that two unknown configurations are identical.
struct Removal: Equatable {
    enum Scope: Equatable {
        case missing
        case legacy(UInt32,UInt32)
        case current(Policy)
    }
    let enabled: Bool
    let scope: Scope

    init?(config: NEFilterProviderConfiguration?, enabled: Bool, provider: String) {
        self.enabled = enabled
        guard let c = config else {
            guard !enabled else { return nil }
            scope = .missing
            return
        }
        guard c.filterDataProviderBundleIdentifier == provider, c.filterSockets, !c.filterPackets else { return nil }
        if let p = Policy(config:c,provider:provider) {
            scope = .current(p)
            return
        }
        guard let f = c.vendorConfiguration, f.count == 3,
              f["format"] as? String == "haven.uid.v1",
              let a = f["work"] as? String, let b = f["owner"] as? String,
              let work = UInt32(a), let owner = UInt32(b),
              String(work) == a, String(owner) == b,
              havenUser(work), havenUser(owner), work != owner else { return nil }
        scope = .legacy(work,owner)
    }
}
