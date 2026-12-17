// Regression tests for the idle/pause policy. Put next to policy.mjs and run: node --test regression.test.mjs
// Groups: Q1 = false pause while work runs, Q2 = work arriving during pause, Q3 = repeated wake, timeout, recovery.
// Tests marked [keep] lock in behaviour that is already correct; the others fail on the original policy.mjs.
import test from "node:test";
import assert from "node:assert/strict";
import {step, initial, IDLE_MS as T, LIMIT_MS as D} from "./policy.mjs";

const G=3000;
const idle=Object.freeze({visible:false, requests:0, transfers:0, writes:0, streaming:false, dirty:false, busy:false});
const sample=(at,data=idle)=>({at,type:"sample",data});
const busy=at=>sample(at,{...idle,busy:true});
const request=at=>({type:"request",at});
const ack=(at,id,ok=true,extra={})=>({type:"ack",at,id,ok,...extra});
const verified=(at,phase,extra={})=>({type:"verified",at,phase,...extra});
const every=(a,b,ms=1000)=>{const o=[];for(let t=a;t<=b;t+=ms)o.push(sample(t));return o;};
function run(state,...events){
  const effects=[];
  for(const e of events){
    const r=step(Object.freeze(state),Object.freeze(e));
    state=r.state;
    if(r.effect) effects.push(r.effect);
  }
  return {state,effects};
}
const ops=r=>r.effects.map(e=>e.op+e.id);

// ---------- Q1: false pause while background work runs ----------
test("Q1-a two quiet samples 120 s apart are not 120 s of observed idle",()=>{
  assert.deepEqual(run(initial({maxGapMs:G}),sample(0),sample(T)).effects,[]);
  assert.deepEqual(run(initial({maxGapMs:G}),sample(0),sample(600000)).effects,[]);
});
test("Q1-b a hole longer than the max gap restarts the idle timer",()=>{
  const r=run(initial({maxGapMs:G}),...every(0,60000),...every(64000,64000+T));
  assert.deepEqual(ops(r),["pause1"]);
  assert.equal(r.state.started,64000+T);
});
test("Q1-c [keep] one sample per second still pauses at exactly 120 s",()=>{
  assert.deepEqual(run(initial({maxGapMs:G}),...every(0,T-1000)).effects,[]);
  assert.deepEqual(ops(run(initial({maxGapMs:G}),...every(0,T))),["pause1"]);
});
test("Q1-d the gap guard survives saving state as JSON between steps",()=>{
  let s=initial({maxGapMs:G}); const out=[];
  for(const e of [sample(0),sample(T),sample(T+1000)]){
    const r=step(JSON.parse(JSON.stringify(s)),e); s=r.state; if(r.effect) out.push(r.effect);
  }
  assert.deepEqual(out,[]);
});
test("Q1-e [keep] without a max gap the old sparse behaviour is unchanged",()=>{
  assert.deepEqual(ops(run(initial(),sample(0),sample(T))),["pause1"]);
});
test("Q1-f [keep] every activity kind or missing field interrupts the timer",()=>{
  for(const k of Object.keys(idle)){
    const bad=typeof idle[k]==="boolean"?true:1;
    for(const v of [bad,undefined,null,NaN,"0"]){
      assert.deepEqual(run(initial({maxGapMs:G}),...every(0,60000),sample(61000,{...idle,[k]:v}),...every(62000,T+1000)).effects,[],k+"="+String(v));
    }
  }
  for(const e of [request(60500),{type:"write",at:60500},{type:"x",at:60500}]){
    assert.deepEqual(run(initial({maxGapMs:G}),...every(0,60000),e,...every(61000,T+1000)).effects,[]);
  }
});

// ---------- Q2: work that arrives while pausing or paused ----------
test("Q2-a [keep] work before the pause is confirmed survives later idle samples",()=>{
  const r=run(initial(),sample(0),sample(T),request(T+1),...every(T+2,T+5000),ack(T+6000,1));
  assert.deepEqual(ops(r),["pause1","resume2"]);
  assert.equal(r.state.phase,"resuming");
});
test("Q2-b [keep] work while paused resumes exactly once",()=>{
  const r=run(initial(),sample(0),sample(T),ack(T+1,1),request(T+2),request(T+3),busy(T+4),sample(T+5));
  assert.deepEqual(ops(r),["pause1","resume2"]);
});
test("Q2-c a rebuilt instance can start in unknown instead of assuming active",()=>{
  const r=run(initial({phase:"unknown"}),request(5),sample(6));
  assert.equal(r.state.phase,"unknown");
  assert.deepEqual(r.effects,[]);
});
test("Q2-d work that arrived while unknown is served after a verified paused",()=>{
  const r=run(initial(),sample(0),sample(T),sample(T+D),request(T+D+1),verified(T+D+2,"paused"));
  assert.deepEqual(ops(r),["pause1","resume2"]);
  assert.equal(r.state.phase,"resuming");
});
test("Q2-e verified active starts a fresh 120 s with no carried-over credit",()=>{
  const r=run(initial(),sample(0),sample(T),sample(T+D),verified(T+D+1,"active"),...every(T+D+2,T+D+1+T-1000));
  assert.equal(r.state.phase,"active");
  assert.deepEqual(ops(r),["pause1"]);
});

// ---------- Q3: repeated wake, timeout and recovery ----------
test("Q3-a [keep] duplicate, late and early acks within one instance change nothing",()=>{
  assert.equal(run(initial(),ack(1,1),sample(2),sample(T+2)).state.phase,"pausing");
  assert.equal(run(initial(),sample(0),sample(T),ack(T+1,1),ack(T+2,1)).state.phase,"paused");
  const r=run(initial(),sample(0),sample(T),ack(T+1,1),request(T+2),ack(T+3,1,false),ack(T+4,1),ack(T+5,2));
  assert.equal(r.state.phase,"active");
  assert.deepEqual(ops(r),["pause1","resume2"]);
});
test("Q3-b [keep] the 10 s deadline: 9999 ms is accepted, 10000 ms is unknown",()=>{
  assert.equal(run(initial(),sample(0),sample(T),ack(T+D-1,1)).state.phase,"paused");
  assert.equal(run(initial(),sample(0),sample(T),ack(T+D,1)).state.phase,"unknown");
});
test("Q3-c [keep] failure, timeout and clock regression stop in unknown with no retry",()=>{
  for(const e of [ack(T+1,1,false),sample(T+D),sample(T-1),{type:"sample",at:T+0.5,data:idle}]){
    const r=run(initial(),sample(0),sample(T),e,...every(T+D+1,4*T,1000),request(4*T+1),ack(4*T+2,1),ack(4*T+3,2));
    assert.equal(r.state.phase,"unknown");
    assert.deepEqual(ops(r),["pause1"]);
  }
});
test("Q3-d an ack from a previous instance cannot confirm the current action",()=>{
  const B=initial({epoch:"B"});
  const base=[sample(0),sample(T),ack(T+1,1,true,{epoch:"B",op:"pause"}),request(T+2)];
  const r=run(B,...base,ack(T+3,2,true,{epoch:"A",op:"resume"}),ack(T+4,2,false,{epoch:"B",op:"resume"}));
  assert.equal(r.state.phase,"unknown");
  assert.deepEqual(r.effects.map(e=>e.epoch),["B","B"]);
  const r2=run(B,...base,ack(T+3,2,true));            // no epoch at all
  assert.equal(r2.state.phase,"resuming");
});
test("Q3-e an ack for the wrong operation is ignored",()=>{
  const r=run(initial({epoch:"B"}),sample(0),sample(T),ack(T+1,1,true,{epoch:"B",op:"resume"}));
  assert.equal(r.state.phase,"pausing");
});
test("Q3-f a pause the executor abandoned on re-check goes back to active",()=>{
  const r=run(initial(),sample(0),sample(T),request(T+1),ack(T+2,1,false,{aborted:true}),...every(T+3,T+3+T-1000));
  assert.equal(r.state.phase,"active");
  assert.deepEqual(ops(r),["pause1"]);
});
test("Q3-g [keep] aborted is not accepted for a resume",()=>{
  const r=run(initial(),sample(0),sample(T),ack(T+1,1),request(T+2),ack(T+3,2,false,{aborted:true}));
  assert.equal(r.state.phase,"unknown");
});
test("Q3-h verified leaves unknown even after the clock went backwards",()=>{
  const r=run(initial(),sample(5000),sample(1000),sample(2000),verified(3000,"active"),sample(4000));
  assert.equal(r.state.phase,"active");
});

// ---------- invariants over random event streams ----------
function rng(seed){return()=>{seed|=0;seed=seed+0x6D2B79F5|0;let t=Math.imul(seed^seed>>>15,1|seed);t=t+Math.imul(t^t>>>7,61|t)^t;return((t^t>>>14)>>>0)/4294967296;};}
function stream(seed){
  // A simulated caller: long quiet stretches (with rare sampling holes), bursts of work,
  // and an executor that acks each action late, twice, with an old id, with a failure, or never.
  const r=rng(seed), ev=[]; let t=0, state=initial({maxGapMs:G}), queue=[], quietMode=true;
  const push=e=>{ev.push(e); const res=step(Object.freeze(state),Object.freeze(e)); state=res.state;
    if(res.effect){ const y=r();
      if(y<0.05) return;                                        // never acknowledged
      const due=e.at+Math.floor(r()*11000);
      const kind=y<0.85?"ok":y<0.90?"fail":y<0.95?"aborted":"stale";
      queue.push({id:res.effect.id,due,kind}); } };
  for(let i=0;i<4000;i++){
    while(queue.length&&queue[0].due<=t){
      const q=queue.shift();
      if(q.kind==="stale"){ push(ack(t,q.id-1,true)); queue.push({...q,kind:"ok",due:t+500}); continue; }
      push(ack(t,q.id,q.kind==="ok",q.kind==="aborted"?{aborted:true}:{}));
      if(r()<0.2) push(ack(t,q.id,true));                      // duplicate
    }
    if(r()<(quietMode?0.004:0.3)) quietMode=!quietMode;
    if(quietMode){ t+=r()<0.01?2000+Math.floor(r()*150000):1000; push(sample(t)); }
    else { t+=Math.floor(r()*1000); push(r()<0.5?request(t):busy(t)); }
  }
  return ev;
}
test("Invariants hold on 300 random streams",()=>{
  let pauses=0,resumes=0,unknowns=0,events=0;
  for(let seed=1;seed<=300;seed++){
    let state=initial({maxGapMs:G}), lastEff=null, wasUnknown=false;
    const hist=[];
    for(const e of stream(seed)){
      events++;
      const before=state;
      const res=step(Object.freeze(state),Object.freeze(e));
      state=res.state; hist.push(e);
      const pendingBefore=before.phase==="pausing"||before.phase==="resuming";
      if(res.effect){
        // I1 at most one action awaits confirmation
        assert.ok(!pendingBefore||(e.type==="ack"&&e.id===before.seq&&e.ok===true),`seed ${seed}: second action while one is pending`);
        // I2 ids are consecutive
        assert.equal(res.effect.id,(lastEff?.id??0)+1,`seed ${seed}: id`);
        // I4 no effect after unknown
        assert.ok(!wasUnknown,`seed ${seed}: effect after unknown`);
        if(res.effect.op==="pause"){
          pauses++;
          // I3 pause only after 120 s of observed quiet: quiet samples, no gap over G, no activity
          let cover=e.at;
          for(let i=hist.length-1;i>=0;i--){
            const h=hist[i];
            if(h.at<e.at-T) break;
            if(h.type==="ack") continue;
            const q=h.type==="sample"&&h.data.busy===false&&h.data.visible===false;
            assert.ok(q,`seed ${seed}: activity inside the idle window`);
            assert.ok(cover-h.at<=G,`seed ${seed}: pause at ${e.at} spans a ${cover-h.at} ms sampling gap`);
            cover=h.at;
          }
          assert.ok(cover-(e.at-T)<=G,`seed ${seed}: window not covered from the start`);
        } else resumes++;
        lastEff={...res.effect,at:e.at};
      }
      // I5 never settled in paused while work arrived after the pause was issued
      if(state.phase==="paused"&&lastEff?.op==="pause"){
        const after=hist.filter(h=>h.at>lastEff.at&&(h.type==="request"||(h.type==="sample"&&h.data.busy)));
        assert.equal(after.length,0,`seed ${seed}: paused with unserved work`);
      }
      if(state.phase==="unknown"){ if(!wasUnknown) unknowns++; wasUnknown=true; }
    }
  }
  console.log(`# random streams: 300, events ${events}, pauses ${pauses}, resumes ${resumes}, ended unknown ${unknowns}`);
});
