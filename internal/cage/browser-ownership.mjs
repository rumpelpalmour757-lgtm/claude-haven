// Shared cross-owner registry for CDP context/target ids. Profile, login,
// private, audit and clipboard each used to keep private tables, so a
// duplicate id handed to one owner could dispose/adopt another owner's
// live context. Claim is synchronous check-and-set: audit and destroyed
// notices run outside the agent mutate queue, so no queue can arbitrate.
export class OwnershipRegistry {
  constructor({ tombstoneCap = 2048 } = {}) {
    this.claims = new Map(); // id -> {owner, kind, hidden, generation}
    this.tombstones = new Map(); // id -> owner
    this.tombstoneCap = tombstoneCap;
    this.generation = 0;
  }

  claim(id, owner, { kind = "target", hidden = false } = {}) {
    if (!id || typeof id !== "string") throw new Error("duplicate browser context");
    const existing = this.claims.get(id);
    if (existing) {
      // Same owner but different kind means a duplicate id was handed back
      // as both context and target; treating it as idempotent corrupts
      // release order (context tombstoned while target still live).
      if (existing.owner === owner && existing.kind === kind) return { id, owner, generation: existing.generation };
      const error = new Error("duplicate browser context");
      error.code = "ownership_conflict";
      throw error;
    }
    if (this.tombstones.has(id)) {
      const error = new Error("duplicate browser context");
      error.code = "ownership_conflict";
      throw error;
    }
    const token = { id, owner, generation: ++this.generation };
    this.claims.set(id, { owner, kind, hidden, generation: token.generation });
    return token;
  }

  // tab() popup adoption: unclaimed ids may be adopted, same-owner is
  // idempotent, foreign/tombstoned ids are vetoed (returns null).
  adopt(id, owner, options = {}) {
    if (!id || typeof id !== "string") return null;
    const { stealFrom = [], ...claimOptions } = options;
    const existing = this.claims.get(id);
    if (existing && existing.owner !== owner && stealFrom.includes(existing.owner) && !this.tombstones.has(id)) {
      this.claims.delete(id);
      try { return this.claim(id, owner, claimOptions); } catch { this.claims.set(id, existing); return null; }
    }
    try { return this.claim(id, owner, claimOptions); } catch { return null; }
  }

  ownerOf(id) { return this.claims.get(id)?.owner; }
  isOwner(id, owner) { return this.claims.get(id)?.owner === owner; }
  isHidden(id) { return Boolean(this.claims.get(id)?.hidden); }
  isTombstoned(id) { return this.tombstones.has(id); }

  release(token, { tombstone = true } = {}) {
    if (!token) return false;
    const existing = this.claims.get(token.id);
    if (!existing || existing.owner !== token.owner || existing.generation !== token.generation) return false;
    this.claims.delete(token.id);
    if (tombstone) {
      this.tombstones.delete(token.id);
      this.tombstones.set(token.id, token.owner);
      while (this.tombstones.size > this.tombstoneCap) this.tombstones.delete(this.tombstones.keys().next().value);
    }
    return true;
  }

  // Release by id+owner when the token was not retained (tab adoption).
  releaseId(id, owner, options) {
    const existing = this.claims.get(id);
    if (!existing || existing.owner !== owner) return false;
    return this.release({ id, owner, generation: existing.generation }, options);
  }
}
