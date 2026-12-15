// The low-level model preserves sparse legacy fixtures. Use controller.mjs for
// continuous sampling, a fresh instance ID and an independent deadline timer.
export const IDLE_MS = 120000;
export const LIMIT_MS = 10000;
export const MAX_GAP_MS = 3000;
const START = new Set(["active", "paused", "unknown"]);

export function initial({phase="active", epoch=null, maxGapMs=null}={}) {
  if (!START.has(phase)) throw new RangeError("Invalid phase");
  if (epoch !== null && (typeof epoch !== "string" || !epoch.trim()))
    throw new TypeError("Invalid instance");
  if (maxGapMs !== null && (!Number.isSafeInteger(maxGapMs) || maxGapMs < 1 || maxGapMs > MAX_GAP_MS))
    throw new RangeError("Invalid sample interval");
  return {
    phase, epoch, maxGap:maxGapMs, since:null, quietAt:null, last:0,
    seq:0, op:null, started:null, wake:false, missed:false,
    review:phase==="unknown" ? 1 : 0,
  };
}

const EMPTY = Object.freeze({
  visible:false, requests:0, transfers:0, writes:0, streaming:false, dirty:false, busy:false,
});
const keys=Object.keys(EMPTY);
export function quiet(data) {
  if (!data || typeof data!=="object" || Array.isArray(data)) return false;
  const proto=Object.getPrototypeOf(data);
  return (proto===Object.prototype || proto===null) &&
    Reflect.ownKeys(data).length===keys.length &&
    keys.every(k=>Object.getOwnPropertyDescriptor(data,k)?.value===EMPTY[k]);
}

export function step(prev, event) {
  const state={...prev};
  const done = (effect=null) => ({state, effect});
  const {type,at}=event ?? {};
  const stayIdle=type==="sample" && quiet(event.data);
  const activity=!stayIdle && !["ack","verified","deadline","fault"].includes(type);
  const scoped=state.epoch!==null;
  const resetIdle=()=>{state.since=null; state.quietAt=null;};
  const settle=(phase)=>{
    resetIdle();
    Object.assign(state,{phase,op:null,started:null,wake:false,missed:false});
  };
  const unknown=()=>{
    const waiting=state.missed || activity || state.phase==="resuming" || state.wake;
    settle("unknown");
    state.review++;
    state.missed=waiting;
    return done();
  };
  function issue(op) {
    if (!Number.isSafeInteger(state.seq+1)) return unknown();
    settle(op==="pause"?"pausing":"resuming");
    state.seq++;
    state.op=op;
    state.started=at;
    const effect={op,id:state.seq};
    if (scoped) effect.epoch=state.epoch;
    return done(effect);
  }

  // Verification is consumed once, and only in the matching review round.
  // A new observation may establish a new clock baseline after a clock fault.
  if (type==="verified") {
    if (state.phase!=="unknown") return done();
    if (scoped && (event.epoch!==state.epoch || event.review!==state.review ||
        typeof event.pendingWork!=="boolean")) return done();
    if (!Number.isSafeInteger(at) || at<0 || !["active","paused"].includes(event.phase)) return done();
    const waiting=state.missed || event.pendingWork===true;
    state.last=at;
    settle(event.phase);
    return event.phase==="paused" && waiting ? issue("resume") : done();
  }
  if (!Number.isSafeInteger(at) || at<state.last || type==="fault") return unknown();
  state.last=at;
  if (state.op && at-state.started>=LIMIT_MS) return unknown();
  if (state.phase==="unknown") {
    if (activity) state.missed=true;
    return done();
  }
  if (type==="deadline") return done();
  if (type==="ack") {
    if (!state.op || event.id!==state.seq) return done();
    if (scoped && (event.epoch!==state.epoch || event.op!==state.op)) return done();
    if (!scoped && (event.epoch!==undefined ||
        (event.op!==undefined && event.op!==state.op))) return done();
    if (event.aborted===true && event.ok===false && state.op==="pause") {
      settle("active");
      return done();
    }
    if (event.ok!==true || (event.aborted!==undefined && event.aborted!==false))
      return unknown();
    if (state.op==="pause" && state.wake) return issue("resume");
    settle(state.op==="pause"?"paused":"active");
    return done();
  }
  if (!stayIdle) {
    resetIdle();
    if (state.phase==="pausing") state.wake=true;
    if (state.phase==="paused") return issue("resume");
    return done();
  }
  if (state.phase==="active") {
    if (state.maxGap!==null && state.since!==null &&
        (!Number.isSafeInteger(state.quietAt) || at-state.quietAt>state.maxGap)) resetIdle();
    state.since??=at;
    state.quietAt=at;
    if (at-state.since>=IDLE_MS) return issue("pause");
  }
  return done();
}
