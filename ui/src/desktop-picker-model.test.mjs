import test from 'node:test';
import assert from 'node:assert/strict';
import { createModel } from './desktop-picker/model.mjs';
const rows = Object.freeze([
  {id:'a',code:'01',label:'Lake',detail:'north'},
  {id:'b',code:'02',label:'Lake',detail:'south'},
  {id:'c',code:'03',label:'Wave',detail:'west',disabled:true}
].map(r => Object.freeze(r)));
const start = {rows,current:'a'};
const ready = async (edit = {}, load = start) => {
  const m=createModel({read:async()=>load, open:async id=>({rows,current:id}), ...edit});
  await m.refresh();
  return m;
};
function gate(){
  let resolve, reject;
  const promise=new Promise((yes,no)=>{resolve=yes;reject=no;});
  return {promise,resolve,reject};
}
test('selection does not activate an item, and equal labels remain distinct', async()=>{
  const m=await ready();
  assert.ok(m.select('b'));assert.equal(m.get().choice,'b');assert.equal(m.get().current,'a');
  assert.ok(await m.open());assert.equal(m.get().current,'b');
});
test('a second open while pending cannot duplicate work or redirect it', async()=>{
  const g=gate(),calls=[];
  const m=await ready({open:async id=>{calls.push(id);return g.promise;}});
  m.select('b');const first=m.open();const extra=m.open();
  m.select('a');assert.deepEqual(calls,['b']);assert.equal(m.get().busy,true);
  assert.equal(m.get().current,'a');assert.equal(m.get().choice,'b');
  g.resolve({rows,current:'b'});await Promise.all([first,extra]);
  assert.deepEqual(calls,['b']);assert.equal(m.get().current,'b');assert.equal(m.get().busy,false);
});
test('failure keeps the previous item, subsequent explicit retry succeeds', async()=>{
  let calls=0;
  const m=await ready({open:async id=>{if(++calls===1)throw Error('simulated');return {rows,current:id}}});
  m.select('b');assert.equal(await m.open(),false);
  assert.equal(m.get().problem,'open');assert.equal(m.get().current,'a');
  assert.equal(m.get().choice,'b');assert.equal(calls,1);
  assert.ok(await m.open());assert.equal(m.get().current,'b');assert.equal(calls,2);
});
test('no operation on unknown, unavailable or already current rows', async()=>{
  let calls=0;const m=await ready({open:async()=>{calls++;return start;}});
  for(const id of ['a','c','missing']){m.select(id);await m.open();}
  assert.equal(calls,0);
});
test('an older response cannot overwrite the newest value or error',async()=>{
  for(const success of [false,true]){
    const a=gate(),b=gate(),list=[a,b];const m=createModel({read:()=>list.shift().promise});
    const p=m.refresh(),q=m.refresh();
    b.resolve({rows,current:'b'});await q;
    if(success)a.resolve(start);else a.reject(Error('stale'));
    await p;assert.equal(m.get().current,'b');assert.equal(m.get().problem,'');
  }
});
test('reorder uses identity and removal clears the selection',async()=>{
  const q=[start,{current:'a',rows:[...rows].reverse()},{current:'a',rows:[rows[0]]}];
  const m=await ready({read:async()=>q.shift()});m.select('b');await m.refresh();
  assert.equal(m.get().choice,'b');await m.refresh();assert.equal(m.get().choice,null);
});
test('no unconfirmed change or malformed snapshot is accepted',async()=>{
  const m=await ready({open:async()=>({rows,current:'a'})});
  m.select('b');assert.equal(await m.open(),false);assert.equal(m.get().current,'a');
  for(const input of [{rows:[rows[0],rows[0]],current:'a'},{rows:null},{rows,current:'d'}]){
    const invalid=await ready({},input);assert.equal(invalid.get().problem,'read');assert.equal(invalid.get().current,null);
  }
});
test('disposal prevents late notifications',async()=>{
  const job=gate();const m=createModel({read:()=>job.promise});let calls=0;
  m.subscribe(()=>calls++);const late=m.refresh();m.detach();const old=calls;
  job.resolve(start);await late;assert.equal(calls,old);assert.equal(m.get().current,null);
});
test('200 deterministic reorder and disable cases preserve identity',async()=>{
  let seed=731;const random=()=>((seed=(Math.imul(1664525,seed)+1013904223)>>>0)/4294967296);
  for(let iter=0;iter<200;iter++){
    const next=[...rows].filter(x=>x.id==='a'||random()>.25).map(x=>x.id==='b'?{...x,disabled:random()>.4}:x);
    if(random()<.5) next.reverse();
    const batch=[start,{rows:Object.freeze(next),current:'a'}];const m=await ready({read:async()=>batch.shift()});
    m.select('b');await m.refresh();
    assert.equal(m.get().choice,next.some(x=>x.id==='b'&&!x.disabled)?'b':null,'iteration '+iter);
    assert.equal(m.get().current,'a');
  }
});
