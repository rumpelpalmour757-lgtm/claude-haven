// Host test of the same controller used by the workbench. An independent
// in-guest worker reports whether it is writing or just emitting a heartbeat.
import assert from "node:assert/strict";
import {setTimeout as sleep} from "node:timers/promises";
import {createController} from "../../ui/src/idle/controller.mjs";
import {IDLE_MS, MAX_GAP_MS} from "../../ui/src/idle/policy.mjs";

export async function exercise(vm) {
  const controller=createController();
  const {input,review,executor}=controller;
  let identity, last, error, longest=0, count=0;
  let expected="busy", transitioning=false, waking=false;
  const requestMode=mode=>{
    expected=mode;
    transitioning=true;
    vm.mode(mode);
  };
  const read=()=>{
    if(error) throw error;
    vm.check();
    if(last && performance.now()-last.at>MAX_GAP_MS) throw new Error("Missing guest heartbeat");
    return last;
  };
  vm.onBeat(({boot,pid,seq,mode})=>{
    if (error) return;
    try {
      assert.ok(boot && Number.isSafeInteger(pid) && pid>0 && Number.isSafeInteger(seq) && seq>0);
      if(!last) assert.equal(seq,1,"missing initial heartbeat");
      if(mode===expected) transitioning=false;
      else assert.ok(transitioning,"guest changed mode without request");
      assert.ok(mode==="busy" || mode==="quiet");
      identity??={boot,pid};
      assert.ok(boot===identity.boot && pid===identity.pid,"guest rebooted or worker restarted");
      const at=performance.now();
      if(last) {
        assert.equal(seq,last.seq+1,"lost or repeated in-guest work");
        if(!waking) assert.ok(at-last.at<=MAX_GAP_MS,"guest heartbeat gap");
        waking=false;
        if(last.mode==="busy" && mode==="busy") longest=Math.max(longest,at-last.at);
      }
      last={at,mode,seq};
      ++count;
    }catch(e){error=e;}
  });
  const until=async (condition,limit)=>{
    const start=performance.now();
    while(!condition()){
      if(performance.now()-start>limit) throw new Error("Guest condition timed out");
      await sleep(50);
    }
  };
  const sample=()=>{
    const busy=read()?.mode!=="quiet";
    return {visible:false,requests:0,writes:busy?1:0,transfers:0,streaming:false,dirty:false,busy};
  };
  await vm.start?.();
  await until(()=>read()?.mode==="busy",90000);
  assert.equal(await vm.status(),"running");
  assert.equal(review.confirm(review.begin(),{phase:"active",settled:true,pendingWork:false}).canRun,true);
  const start=performance.now(), first=last.seq;
  while(vm.continueWork?.() || performance.now()-start<IDLE_MS+3000){
    assert.equal(read().mode,"busy");
    const state=input.sample(sample());
    assert.equal(state.phase,"active","active job interrupted");
    assert.equal(state.available,null);
    assert.equal(state.canRun,true);
    await sleep(900);
  }
  assert.equal(await vm.status(),"running");
  assert.equal(read().mode,"busy");
  const busyMs=Math.floor(performance.now()-start), writes=last.seq-first;
  assert.ok(writes>=30 && longest<=MAX_GAP_MS);
  console.log("BUSY",JSON.stringify({busyMs,writes,maxGapMs:Math.round(longest)}));
  requestMode("quiet");
  await until(()=>read().mode==="quiet",10000);
  const quietStart=performance.now();
  while(input.sample(sample()).available!=="pause"){
    assert.equal(input.status().phase,"active");
    if(performance.now()-quietStart>2*IDLE_MS+5000) throw new Error("No continuous quiet interval");
    await sleep(900);
  }
  const quietMs=Math.ceil(performance.now()-quietStart);
  assert.ok(quietMs>=IDLE_MS);
  // No other source of work exists in this disposable guest. Stop admission
  // before re-reading the worker state. Do not call a shutdown entry point.
  const pause=executor.claim({gateClosed:true,pendingWork:false,data:sample()});
  assert.equal(pause?.op,"pause");
  await vm.pause();
  assert.equal(await vm.status(),"paused");
  assert.equal(executor.complete({...pause,ok:true}).phase,"paused");
  await sleep(300); // let any serial bytes already in flight arrive
  if(error) throw error;
  vm.check();
  const frozen=last.seq;
  await sleep(3200);
  assert.equal(last.seq,frozen,"guest continued to run during pause");
  assert.equal(await vm.status(),"paused");
  // Hold the new request on the host until the same guest is back.
  assert.equal(input.request().available,"resume");
  assert.equal(input.request().canRun,false);
  const wake=executor.claim();
  assert.equal(wake?.op,"resume");
  assert.equal(executor.claim(),null);
  if(error) throw error;
  vm.check();
  assert.equal(last.seq,frozen,"guest moved before wake request");
  waking=true;
  await vm.resume();
  assert.equal(await vm.status(),"running");
  await until(()=>{if(error)throw error;vm.check();return last.seq>frozen;},7000);
  assert.equal(executor.complete({...wake,ok:true}).canRun,true);
  requestMode("busy");
  await until(()=>read().mode==="busy",6000);
  const resumed=last.seq;
  await until(()=>read().seq>=resumed+5,12000);
  assert.equal(read().mode,"busy");
  assert.equal(input.sample(sample()).phase,"active");
  assert.ok(longest<=MAX_GAP_MS);
  assert.equal(await vm.status(),"running");
  assert.equal(read().mode,"busy");
  const result={idleThresholdMs:IDLE_MS,heartbeatLimitMs:MAX_GAP_MS,busyMs,writes,quietMs,pausedMsAtLeast:3200,frozen,postWakeWrites:last.seq-resumed,
    totalBeats:count,sameBoot:true,sameWorker:true,continuousSequence:true,maxBusyGapMs:Math.ceil(longest)};
  console.log("WORKER",JSON.stringify(result));
  return result;
}
