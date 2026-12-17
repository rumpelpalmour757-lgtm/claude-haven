// Shared decision coordinator. No machine commands, IPC, disk or account data.
// Web Crypto and performance are available in the local webview and in Node 22 and later.
import {initial, step, quiet, MAX_GAP_MS, LIMIT_MS} from "./policy.mjs";

const clockDefault={
  now:()=>Math.floor(performance.now()),
  after(ms,fn){
    const timer=setTimeout(fn,ms);
    timer.unref?.();
    return ()=>clearTimeout(timer);
  },
};

// Keep review and executor private. Give event producers only the input port.
// A caller owns the durable work queue and must serialize claim + dispatch
// with admissions. This model has no access to those resources.
export function createController({maxGapMs=MAX_GAP_MS,clock=clockDefault}={}) {
  if (!Number.isSafeInteger(maxGapMs) || maxGapMs<1 || maxGapMs>MAX_GAP_MS)
    throw new RangeError("Sample gap must be between 1 and 3000 ms");
  const epoch=globalThis.crypto.randomUUID();
  let state=initial({epoch,phase:"unknown",maxGapMs});
  let action=null, sent=false, cancel=null, ticket=null;
  const view=()=>Object.freeze({
    phase:state.phase, canRun:state.phase==="active",
    available:!sent && action ? action.op : null,
    waiting:state.missed || state.wake || state.phase==="resuming",
  });
  function time() {
    try { return clock.now(); } catch { return NaN; }
  }
  function arm(current,ms) {
    try {
      cancel=clock.after(ms,()=>{
        if (current!==action) return;
        cancel=null;
        accept({type:"deadline"});
        if (current===action) arm(current,LIMIT_MS-(state.last-state.started));
      });
      if (typeof cancel!=="function") throw new TypeError("Missing timer cancellation");
    } catch {
      cancel=null;
      accept({type:"fault"});
    }
  }
  function accept(event) {
    const r=step(state,{...event,at:time()});
    state=r.state;
    if (ticket && (state.phase!=="unknown" || ticket.review!==state.review)) ticket=null;
    if (action && (!state.op || action.id!==state.seq)) {
      action=null;
      sent=false;
      cancel?.();
      cancel=null;
    }
    if (r.effect) {
      action=Object.freeze(r.effect);
      arm(action,LIMIT_MS);
    }
    // No operation was handed off. It is safe to abandon only this local proposal.
    if (action?.op==="pause" && !sent && state.wake) abandon();
    return view();
  }
  function abandon() {
    return accept({type:"ack",...action,ok:false,aborted:true});
  }
  function status() {
    return action ? accept({type:"deadline"}) : view();
  }
  function claim(check={}) {
    status();
    if (!action || sent) return null;
    if (action.op==="pause") {
      if (check?.gateClosed!==true || check.pendingWork!==false || !quiet(check.data) ||
          state.last-state.started>maxGapMs) {
        abandon();
        return null;
      }
    }
    sent=true;
    return action;
  }
  function complete(reply) {
    status();
    if (!action || !sent || reply?.epoch!==epoch || reply.id!==action.id ||
        reply.op!==action.op) return view();
    // Once handed off, a cancellation cannot be proved locally. Require review.
    if (reply.aborted!==undefined && reply.aborted!==false) return accept({type:"fault"});
    return accept({type:"ack",...action,ok:reply.ok});
  }
  function begin() {
    if (status().phase!=="unknown") return null;
    ticket=Object.freeze({epoch,review:state.review});
    return ticket;
  }
  function confirm(token, observation) {
    if (!ticket || token!==ticket || observation?.settled!==true ||
        !["active","paused"].includes(observation.phase) ||
        typeof observation.pendingWork!=="boolean") return view();
    ticket=null;
    return accept({type:"verified",...token,phase:observation.phase,
      pendingWork:observation.pendingWork});
  }
  return Object.freeze({
    input:Object.freeze({sample:data=>accept({type:"sample",data}),
      request:()=>accept({type:"request"}),status}),
    executor:Object.freeze({claim,complete}),
    review:Object.freeze({begin,confirm}),
  });
}
