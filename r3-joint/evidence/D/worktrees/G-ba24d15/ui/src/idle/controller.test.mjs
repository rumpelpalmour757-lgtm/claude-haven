import test from "node:test";
import assert from "node:assert/strict";
import {createController} from "./controller.mjs";
import {initial, step, MAX_GAP_MS as G, IDLE_MS as T, LIMIT_MS as D} from "./policy.mjs";

const idle=Object.freeze({visible:false,requests:0,transfers:0,writes:0,streaming:false,dirty:false,busy:false});
const gate=Object.freeze({gateClosed:true,pendingWork:false,data:idle});
const observation=(phase="active",pendingWork=false)=>({phase,pendingWork,settled:true});
function rig(settings={}) {
  let at=0;
  const timers=new Map();
  const clock={now:()=>at,after(ms,f){timers.set(f,at+ms);return ()=>timers.delete(f);}};
  const api=createController({clock,...settings});
  const advance=ms=>{
    at+=ms;
    for (const [f,due] of [...timers]) if (due<=at && timers.delete(f)) f();
  };
  function sampleAfter(ms=1000,data=idle) {
    advance(ms);
    return api.input.sample(data);
  }
  function confirm(phase="active",pendingWork=false) {
    const token=api.review.begin();
    assert.ok(token);
    return api.review.confirm(token,observation(phase,pendingWork));
  }
  function ready(){
    sampleAfter(0);
    for(let i=0;i<T/1000;i++) sampleAfter();
    assert.equal(api.input.status().available,"pause");
  }
  function pause(){
    ready();
    const a=api.executor.claim(gate);
    assert.equal(a?.op,"pause");
    return a;
  }
  return {...api,advance,sampleAfter,confirm,ready,pause,timers,set:t=>{at=t;}};
}
const ok=a=>({...a,ok:true});
const active=()=>{const r=rig();r.confirm();return r;};

test("rebuild always starts closed and an ordinary producer cannot confirm",()=>{
  const r=rig();
  assert.deepEqual(Object.keys(r.input).sort(),["request","sample","status"]);
  assert.equal(r.input.status().canRun,false);
  r.input.request();
  assert.equal(r.sampleAfter(T).phase,"unknown");
  assert.equal(r.confirm("paused").available,"resume");
  const resume=r.executor.claim();
  assert.equal(r.executor.complete(ok(resume)).canRun,true);
});
test("the default gap is active and cannot be silently disabled",()=>{
  for (const n of [0,-1,null,NaN,Infinity,1.5,"3000",G+1]) assert.throws(()=>rig({maxGapMs:n}));
  const r=active(); r.sampleAfter(0);
  assert.equal(r.sampleAfter(T).available,null);
  r.ready();
});
test("exactly 3s is accepted, 3001ms resets even if a status read intervenes",()=>{
  for (const gap of [G,G+1]) {
    const r=active(); r.sampleAfter(0);
    for(let i=0;i<117;i++) r.sampleAfter();
    r.advance(2000);r.input.status();
    assert.equal(r.sampleAfter(gap-2000).available,gap===G?"pause":null);
  }
});
test("a brief request, an extra flag or an incomplete sample breaks continuity",()=>{
  for (const data of [null,{...idle,audio:true},{...idle,writes:1},{...idle,dirty:true},
    {...idle,visible:true}, {...idle,requests:undefined},Object.create(idle),"request"]) {
    const r=active(); r.sampleAfter(0);
    for(let i=0;i<119;i++) r.sampleAfter();
    if(data==="request") r.input.request(); else r.input.sample(data);
    assert.equal(r.sampleAfter().available,null);
  }
});
test("a fresh complete final check and closed admission gate are mandatory",()=>{
  for (const check of [null,{}, {...gate,pendingWork:true},{...gate,gateClosed:false},
    {...gate,data:{...idle,streaming:true}}, {...gate,data:{...idle,transfers:1}}]){
    const r=active();r.ready();
    assert.equal(r.executor.claim(check),null);
    assert.equal(r.input.status().canRun,true);
    assert.equal(r.executor.claim(gate),null);
    assert.equal(r.timers.size,0);
  }
});
test("an unclaimed pause expires after a sampling gap",()=>{
  const r=active();r.ready();r.advance(G+1);
  assert.equal(r.executor.claim(gate),null);
  assert.equal(r.input.status().phase,"active");
});
test("new work before claim cancels locally and starts a new idle period",()=>{
  const r=active();r.ready();r.input.request();
  assert.equal(r.executor.claim(gate),null);
  assert.equal(r.input.status().canRun,true);
  assert.equal(r.sampleAfter().available,null);
  assert.equal(r.pause().id,2);
});
test("new work after claim waits, then requests one wake with no duplicate delivery",()=>{
  const r=active();const a=r.pause();
  assert.equal(r.executor.claim(gate),null);
  for(let i=0;i<50;i++) assert.equal(r.input.request().canRun,false);
  r.sampleAfter();
  assert.equal(r.executor.complete(ok(a)).available,"resume");
  const wake=r.executor.claim();
  assert.equal(wake.op,"resume");
  assert.equal(r.executor.claim(),null);
  assert.equal(r.executor.complete(ok(a)).phase,"resuming");
  assert.equal(r.executor.complete(ok(wake)).canRun,true);
  assert.equal(r.timers.size,0);
});
test("missing action, wrong action, old session and wrong ID cannot confirm",()=>{
  const r=active(),a=r.pause(),old=active().pause();
  assert.notEqual(a.epoch,old.epoch);
  for(const reply of [null,ok(old),{...ok(a),op:undefined},{...ok(a),op:"resume"},
    {...ok(a),id:"1"},{...ok(a),epoch:undefined}])
    assert.equal(r.executor.complete(reply).phase,"pausing");
  assert.equal(r.executor.complete({...a,ok:false}).phase,"unknown");
});
test("an ambiguous or cancelled dispatched command cannot silently succeed",()=>{
  for (const value of [{ok:true,aborted:true},{aborted:true},{ok:false,aborted:true},
      {ok:1},{ok:true,aborted:0},{}]){
    const r=active(),a=r.pause();
    assert.equal(r.executor.complete({...a,...value}).phase,"unknown");
    assert.equal(r.executor.complete(ok(a)).phase,"unknown");
  }
});
test("deadline fires with no samples; late confirmation cannot resume",()=>{
  const r=active(),a=r.pause();
  r.advance(D-1);
  assert.equal(r.input.status().phase,"pausing");
  r.advance(1);
  assert.equal(r.timers.size,0);
  assert.equal(r.executor.complete(ok(a)).phase,"unknown");
  assert.equal(r.executor.claim(),null);
});
test("a timed-out resume remembers work through verification",()=>{
  const r=active();r.executor.complete(ok(r.pause()));
  r.input.request();const a=r.executor.claim();
  r.advance(D);
  assert.equal(r.executor.complete(ok(a)).phase,"unknown");
  assert.equal(r.confirm("paused").available,"resume");
  const b=r.executor.claim();
  assert.equal(b.id,a.id+1);
  assert.equal(r.executor.complete(ok(b)).phase,"active");
});
test("stale, forged, cross-session and reused review handles cannot reopen admission",()=>{
  const r=rig(),other=rig();
  const old=r.review.begin(),fresh=r.review.begin();
  for(const k of [old,other.review.begin(),{...fresh},null])
    assert.equal(r.review.confirm(k,observation()).canRun,false);
  assert.equal(r.review.confirm(fresh,observation()).canRun,true);
  r.pause();r.advance(D);
  assert.equal(r.review.confirm(fresh,observation()).phase,"unknown");
  assert.equal(r.confirm("paused",true).available,"resume");
});
test("a check must confirm that earlier actions settled and report the actual queue",()=>{
  const r=rig(),k=r.review.begin();
  for (const v of [null,{phase:"active",settled:true},{...observation(),settled:false},
      {...observation(),pendingWork:"false"},observation("pausing")]) {
    assert.equal(r.review.confirm(k,v).phase,"unknown");
  }
  assert.equal(r.review.confirm(k,observation()).phase,"active");
});
test("late timer from an old operation cannot affect the next one",()=>{
  const r=active(),a=r.pause(),[old]=r.timers.keys();
  r.input.request();r.executor.complete(ok(a));const b=r.executor.claim();
  old();
  assert.equal(r.timers.size,1);
  assert.equal(r.executor.complete(ok(b)).canRun,true);
});
test("clock regression needs a new confirmation; negative time cannot reset it",()=>{
  const r=active();r.sampleAfter(5000);r.set(1);
  assert.equal(r.input.request().phase,"unknown");
  r.set(-1);assert.equal(r.confirm().phase,"unknown");
  r.set(2);assert.equal(r.confirm("paused").available,"resume");
});
test("failure to schedule a timer blocks dispatch",()=>{
  let t=0;
  const r=rig({clock:{now:()=>t,after(){throw new Error("timer unavailable");}}});
  r.confirm();
  for(;t<=T;t+=1000) r.input.sample(idle);
  assert.equal(r.input.status().phase,"unknown");
  assert.equal(r.executor.claim(gate),null);
});
test("model rejects missing operation and ambiguous abort in a scoped instance",()=>{
  const s=initial({epoch:"B"});
  const feed=(state,at)=>step(state,{type:"sample",at,data:idle}).state;
  const p=feed(feed(s,0),T);
  const ack={type:"ack",epoch:"B",at:T+1,id:1,ok:true};
  assert.equal(step(p,ack).state.phase,"pausing");
  for(const ok of [true,undefined]) assert.equal(step(p,{...ack,op:"pause",ok,aborted:true}).state.phase,"unknown");
  assert.equal(step(p,{...ack,op:"pause",ok:false,aborted:true}).state.phase,"active");
});
test("model rejects a prior session or review number when verifying",()=>{
  const u=initial({phase:"unknown",epoch:"B"});
  const v={type:"verified",phase:"active",at:0,epoch:"B",review:u.review,pendingWork:false};
  for(const extra of [{epoch:"A"},{epoch:undefined},{review:undefined},{review:0},{at:-1}])
    assert.equal(step(u,{...v,...extra}).state.phase,"unknown");
  assert.equal(step(u,v).state.phase,"active");
});
test("300 consecutive recovery cycles handle work and stale confirmations after each reset",()=>{
  const r=active();
  let previous=null, id=0;
  for (let i=0;i<300;i++) {
    const a=r.pause();
    assert.equal(a.id,++id);
    if(previous){
      assert.equal(r.executor.complete(ok(previous)).phase,"pausing");
    }
    r.input.request();
    if(i%3===0){
      r.advance(D); // pause confirmation missing
    }else if(i%3===1){
      r.executor.complete({...a,ok:false}); // pause failed
    }else{
      r.executor.complete(ok(a));
      const b=r.executor.claim();
      assert.equal(b.id,++id);
      r.advance(D); // resume confirmation missing
      assert.equal(r.executor.complete(ok(b)).phase,"unknown");
    }
    assert.equal(r.input.status().phase,"unknown");
    assert.equal(r.executor.claim(gate),null);
    assert.equal(r.timers.size,0);
    const k=r.review.begin();
    r.input.request();
    assert.equal(r.executor.complete(ok(a)).phase,"unknown");
    if (i%2===0) {
      assert.equal(r.review.confirm(k,observation("paused")).available,"resume");
      const c=r.executor.claim();
      assert.equal(c.id,++id);
      assert.equal(c.op,"resume");
      assert.equal(r.executor.claim(),null);
      assert.equal(r.executor.complete(ok(c)).canRun,true);
      previous=c;
    } else {
      assert.equal(r.review.confirm(k,observation("active",true)).canRun,true);
      previous=a;
    }
    assert.equal(r.timers.size,0);
    assert.equal(r.input.request().phase,"active");
  }
  assert.equal(id,550);
});
test("default clock rejects a late reply after a real ten-second wait",async()=>{
  const r=createController();
  const k=r.review.begin();
  r.review.confirm(k,observation("paused",true));
  const a=r.executor.claim();
  assert.equal(a.op,"resume");
  await new Promise(resolve=>setTimeout(resolve,D+100));
  assert.equal(r.executor.complete(ok(a)).phase,"unknown");
  assert.equal(r.input.status().canRun,false);
});
