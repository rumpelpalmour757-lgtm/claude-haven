import test from "node:test";
import assert from "node:assert/strict";
import {step, initial, IDLE_MS as T, LIMIT_MS as D} from "./policy.mjs";

const idle=Object.freeze({visible:false, requests:0, transfers:0, writes:0, streaming:false, dirty:false, busy:false});
const sample=(at,data=idle)=>({at,type:"sample",data});
const request=at=>({type:"request",at});
const ack=(at,id,ok=true)=>({type:"ack",at,id,ok});
function run(...events) {
  let state=initial(), effects=[];
  for(const event of events){
    const r=step(Object.freeze(state),Object.freeze(event));
    state=r.state;
    if(r.effect) effects.push(r.effect);
  }
  return {state,effects};
}
const first=[sample(0),sample(T)];
test("idle boundary and no duplicate requests",()=>{
  assert.deepEqual(run(sample(0),sample(T-1)).effects,[]);
  assert.deepEqual(run(...first,sample(T+1)).effects,[{op:"pause",id:1}]);
});
test("missing or busy fields reset the counter",()=>{
  for(const k of Object.keys(idle)){
    for(const value of [undefined,null,typeof idle[k]==="boolean"?true:1]){
      assert.deepEqual(run(sample(0),sample(T-1,{...idle,[k]:value}),sample(T)).effects,[]);
    }
  }
});
test("activity before confirmation is remembered",()=>{
  const r=run(...first,request(T+1),sample(T+2),ack(T+3,1),request(T+4),ack(T+5,1),ack(T+6,2));
  assert.equal(r.state.phase,"active");
  assert.deepEqual(r.effects,[{op:"pause",id:1},{op:"resume",id:2}]);
});
test("only a matching acknowledgement advances a pending request",()=>{
  assert.equal(run(...first,ack(T+1,2)).state.phase,"pausing");
  assert.equal(run(...first,ack(T+1,1),request(T+2)).state.phase,"resuming");
});
test("an error or deadline freezes further commands",()=>{
  for(const e of [sample(T+D),ack(T+D,1),ack(T+1,1,false),sample(T-1)]){
    const r=run(...first,e,ack(T+D+1,1),request(T+D+2),sample(3*T));
    assert.equal(r.state.phase,"unknown");
    assert.equal(r.effects.length,1);
  }
});
test("no previous idle credit after a complete cycle",()=>{
  const r=run(...first,ack(T+1,1),request(T+2),ack(T+3,2),sample(2*T+4));
  assert.equal(r.state.phase,"active");
  assert.equal(r.effects.length,2);
});
