// Uses only a newly spawned, networkless Linux VM. Never opens an installed VM.
import {spawn} from "node:child_process";
import {createConnection} from "node:net";
import {createInterface} from "node:readline";
import {resolve,join} from "node:path";
import {mkdtemp,rm,stat} from "node:fs/promises";
import {setTimeout as sleep} from "node:timers/promises";
import {once} from "node:events";
import assert from "node:assert/strict";
import {exercise} from "./exercise.mjs";

const image=resolve(process.argv[2]);
const tmp=await mkdtemp("/tmp/hv-");
const vm=spawn("qemu-system-x86_64",[
  "-machine","pc,accel=tcg","-m","512","-smp","1","-display","none","-no-reboot",
  "-nodefaults","-nic","none","-serial","stdio","-monitor","none",
  "-qmp","unix:qmp.sock,server=on,wait=off","-kernel",join(image,"vmlinuz"),
  "-initrd",join(image,"initramfs.cpio.gz"),"-append","console=ttyS0,115200 quiet panic=-1 rdinit=/init",
],{cwd:tmp,stdio:["pipe","pipe","inherit"]});
let qmp, failure, nextID=0;
const fail=e=>{failure??=e;};
const check=()=>{if(failure)throw failure;};
vm.on("error",fail);
vm.stdin.on("error",fail);
vm.once("exit",()=>fail(new Error("Test guest exited")));
const serial=createInterface({input:vm.stdout});
try {
  const socket=join(tmp,"qmp.sock");
  for(let i=0;!(await stat(socket).catch(()=>null))?.isSocket();i++){
    check();
    if(i>=200) throw new Error("QMP did not start");
    await sleep(50);
  }
  qmp=createConnection(socket);
  qmp.on("error",fail);
  const incoming=createInterface({input:qmp})[Symbol.asyncIterator]();
  const read=async()=>{
    const {value,done}=await incoming.next();
    if(done) throw new Error("QMP ended");
    return JSON.parse(value);
  };
  const command=async execute=>{
    const id=++nextID;
    qmp.write(JSON.stringify({execute,id})+"\r\n");
    for(;;){
      const row=await read();
      if(row.event)continue;
      assert.equal(row.id,id);
      assert.ok(!row.error && row.return);
      return row.return;
    }
  };
  qmp.setTimeout(8000,()=>qmp.destroy(new Error("QMP timeout")));
  assert.ok((await read()).QMP);
  await command("qmp_capabilities");
  qmp.setTimeout(0);
  await exercise({
    check,mode:mode=>vm.stdin.write(mode+"\n"),
    onBeat:listener=>serial.on("line",line=>{
      const m=line.match(/BEAT ([a-f0-9-]+) (\d+) (\d+) (busy|quiet)$/);
      if(m) listener({boot:m[1],pid:+m[2],seq:+m[3],mode:m[4]});
    }),
    status:async()=> (await command("query-status")).status,
    pause:()=>command("stop"),resume:()=>command("cont"),
  });
} finally {
  qmp?.destroy();
  serial.close();
  if(vm.pid && vm.exitCode===null && vm.signalCode===null){
    const end=once(vm,"exit");
    vm.kill("SIGKILL");
    await end;
  }
  await rm(tmp,{recursive:true,force:true});
}
