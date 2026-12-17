// Independent Linux/rv32 check on a disposable machine, with no network,
// shared disk or account. Only the emulator started below ever receives signals.
import {spawn} from "node:child_process";
import {fileURLToPath} from "node:url";
import {createInterface} from "node:readline";
import {once} from "node:events";
import {readFile} from "node:fs/promises";
import {createHash} from "node:crypto";
import {resolve} from "node:path";
import {setTimeout as sleep} from "node:timers/promises";
import assert from "node:assert/strict";
import {exercise} from "./exercise.mjs";

const dir=resolve(process.argv[2]);
const sha=createHash("sha256").update(await readFile(resolve(dir,"Image"))).digest("hex");
assert.equal(sha,"5f596134705d5aa8e7c8c406695a560d08faaff4a86bc715659e53cbebba6c7e");
const vm=spawn("python3",["-I","-B",fileURLToPath(new URL("./console.py",import.meta.url))],{
  cwd:dir,env:{PATH:"/usr/bin:/bin"},stdio:["pipe","pipe","inherit","pipe"],
});
let buffer="",error,beats=0,busy=0,fileLines;
const fail=e=>{error??=e;};
vm.on("error",fail);
vm.stdin.on("error",fail);
function check(){
  if(error) throw error;
  if(!vm.pid || vm.exitCode!==null || vm.signalCode!==null) throw new Error("VM exited");
}
async function until(test,ms=12000){
  const start=performance.now();
  while(!test()){
    check();
    if(performance.now()-start>=ms)throw new Error("Serial timeout");
    await sleep(20);
  }
}
const write=cmd=>vm.stdin.write(cmd+"\n");
let listen;
vm.stdout.on("data",chunk=>{
  buffer+=chunk.toString().replaceAll("\r","");
  let end;
  while((end=buffer.indexOf("\n"))!==-1){
    const line=buffer.slice(0,end);
    buffer=buffer.slice(end+1);
    if(line.includes("Linux version")) console.log(line.match(/Linux version [0-9.]+/)?.[0]);
    const m=line.match(/BEAT ([a-f0-9-]+) (\d+) (\d+) (busy|quiet)$/);
    if(m){
      beats++;
      if(m[4]==="busy") busy++;
      if(beats===1 || beats%60===0) console.log("Guest",m[2],m[3],m[4]);
      listen?.({boot:m[1],pid:+m[2],seq:+m[3],mode:m[4]});
    }
    const audit=line.match(/AUDIT=\s*(\d+)\s*$/);
    if(audit) fileLines=Number(audit[1]);
  }
});
const states=createInterface({input:vm.stdio[3]})[Symbol.asyncIterator]();
async function status(command="status"){
  check();
  write("@"+command);
  const {value:code}=await states.next();
  if(code==="T") return "paused";
  if(code==="S" || code==="R" || code==="D") return "running";
  throw new Error("Unknown emulator state");
}
async function signal(name,want){
  for(let i=0;i<100;i++) {
    if(await status(i===0?name:"status")===want) return;
    await sleep(15);
  }
  throw new Error("Emulator did not enter "+want);
}
const mode=value=>write("echo "+value+" >/tmp/change && mv /tmp/change /tmp/mode");
try {
  await until(()=>buffer.includes("login:"));
  write("root"); // Empty, disposable default Buildroot console.
  await until(()=>buffer.includes("# "));
  await sleep(200);
  mode("busy");
  const script=[
    "set -e",
    "read -r boot </proc/sys/kernel/random/boot_id",
    "i=0",
    "while :; do",
    " read -r mode </tmp/mode",
    " i=$((i+1))",
    ' if [ "$mode" = busy ]; then echo "$i" >>/tmp/work; fi',
    ' echo "BEAT $boot $$ $i $mode"',
    " sleep 0.5",
    "done",
  ];
  write("cat >/tmp/task <<'TASK'");
  for(const line of script){write(line);await sleep(45);}
  write("TASK");
  await sleep(150);
  await exercise({
    onBeat:f=>{listen=f;write("sh /tmp/task &");},check,mode,status,
    pause:()=>signal("pause","paused"), resume:()=>signal("resume","running"),
  });
  mode("quiet");
  await sleep(1500);
  write('echo AUDIT=$(wc -l </tmp/work)');
  await until(()=>fileLines!==undefined);
  assert.equal(fileLines,busy);
  console.log("VERIFIED guest write count",busy);
} finally {
  if(vm.pid && vm.exitCode===null && vm.signalCode===null){
    const end=once(vm,"exit");
    vm.stdin.end();
    await end;
  }
}
