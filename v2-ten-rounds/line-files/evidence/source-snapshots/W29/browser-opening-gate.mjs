// Gate for target creation during profile/login/new-tab opens.
// Fresh tabs discovered while an open is in flight must not attach
// immediately (attach/create/activate races), but skipping them with
// no replay left no-opener tabs running host timezone/locale/viewport
// forever (wave29). Defer them and drain once when the last open ends.
export class OpeningGate {
  #count = 0;
  #deferred = new Set();
  get active() { return this.#count > 0; }
  begin() { this.#count++; }
  defer(targetId) { if (this.#count > 0) this.#deferred.add(targetId); }
  forget(targetId) { this.#deferred.delete(targetId); }
  // Returns target ids to attach now (only when count reaches zero).
  end() {
    if (this.#count > 0) this.#count--;
    if (this.#count > 0) return [];
    const ids = [...this.#deferred];
    this.#deferred.clear();
    return ids;
  }
}
