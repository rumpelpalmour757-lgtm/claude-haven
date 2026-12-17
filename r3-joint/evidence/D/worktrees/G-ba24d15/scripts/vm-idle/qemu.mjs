// Disposable guest only. QMP travels over child pipes. The single serial
// connection is outbound from QEMU to an ephemeral loopback listener.
import assert from "node:assert/strict";
import {spawn} from "node:child_process";
import {createHash} from "node:crypto";
import {once} from "node:events";
import {mkdtemp, rm, stat, writeFile} from "node:fs/promises";
import {createServer} from "node:net";
import {tmpdir} from "node:os";
import {join, resolve} from "node:path";
import {createInterface} from "node:readline";
import {pathToFileURL} from "node:url";
import {exercise} from "./exercise.mjs";

export async function bounded(task, ms, operation) {
  let timer;
  try {
    const timeout = new Promise((_, reject) => {
      timer = setTimeout(() => reject(new Error(operation + " timed out")), ms);
    });
    return await Promise.race([task, timeout]);
  } finally {
    clearTimeout(timer);
  }
}

export function monitor(input, output) {
  const incoming = createInterface({input})[Symbol.asyncIterator]();
  let nextID = 0;
  async function read() {
    const {value, done} = await incoming.next();
    if (done) throw new Error("QMP ended");
    return JSON.parse(value);
  }
  async function exchange(execute) {
    const id = ++nextID;
    output.write(JSON.stringify({execute, id}) + "\r\n");
    for (;;) {
      const row = await read();
      if (row.event) continue;
      assert.equal(row.id, id, "Unexpected QMP response ID");
      assert.ok(!row.error && row.return, "QMP request failed: " + execute);
      return row.return;
    }
  }
  const command = execute => bounded(exchange(execute), 8000, execute);
  return {
    async start() {
      assert.ok((await bounded(read(), 15000, "QMP greeting")).QMP);
      await command("qmp_capabilities");
    },
    status: async () => (await command("query-status")).status,
    pause: () => command("stop"),
    resume: () => command("cont"),
  };
}

export function parseBeat(line) {
  const match = line.match(/^BEAT ([a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}) (\d+) (\d+) (busy|quiet)$/);
  if (!match) return null;
  return {boot:match[1], pid:+match[2], seq:+match[3], mode:match[4]};
}

async function run(image, binary) {
  const kernel = join(image, "vmlinuz");
  const initrd = join(image, "initramfs.cpio.gz");
  for (const path of [kernel, initrd]) {
    const info = await stat(path);
    assert.ok(info.isFile() && info.size > 0, "Missing guest image");
  }
  const tmp = await mkdtemp(join(tmpdir(), "hv-"));
  let serial, vm, failure, listener, receiveAudit, rejectAudit;
  const writes = createHash("sha256");
  let written = 0;
  const fail = error => {
    failure ??= error;
    if (rejectAudit) {
      const reject = rejectAudit;
      rejectAudit = null;
      receiveAudit = null;
      reject(failure);
    }
  };
  function check() {
    if (failure) throw failure;
  }
  const server = createServer(socket => {
    if (serial) return socket.destroy();
    serial = socket;
    server.close();
    socket.on("error", fail);
    socket.once("close", () => fail(new Error("Serial connection lost")));
    createInterface({input:socket}).on("line", line => {
      const audit = /^AUDIT ([a-f0-9]{64})$/.exec(line);
      if (audit) {
        if (!receiveAudit) return fail(new Error("Unexpected guest audit"));
        const resolve = receiveAudit;
        receiveAudit = null;
        rejectAudit = null;
        return resolve(audit[1]);
      }
      const beat = parseBeat(line);
      if (beat) {
        if (beat.mode === "busy") {
          writes.update(beat.boot + " " + beat.pid + " " + beat.seq + "\n");
          ++written;
        }
        if (listener) listener(beat);
        else fail(new Error("Unexpected early guest heartbeat"));
      } else if (line.startsWith("BEAT ")) fail(new Error("Malformed guest heartbeat"));
    });
  });
  server.on("error", fail);
  try {
    server.listen(0, "127.0.0.1");
    await bounded(once(server, "listening"), 5000, "Listening for serial port");
    const env = Object.fromEntries(Object.entries(process.env).filter(([name]) =>
      /^(?:SystemRoot|WinDir|TEMP|TMP|TMPDIR|PATH|PATHEXT|SYSTEMDRIVE|LANG)$/i.test(name)));
    vm = spawn(binary, [
      "-machine", "pc,accel=tcg", "-m", "512", "-smp", "1", "-display", "none", "-no-reboot",
      "-nodefaults", "-nic", "none", "-serial", "tcp:127.0.0.1:" + server.address().port,
      "-monitor", "none", "-qmp", "stdio", "-S", "-kernel", kernel, "-initrd", initrd,
      "-append", "console=ttyS0,115200 quiet panic=-1 rdinit=/init",
    ], {cwd:tmp, env, windowsHide:true, stdio:["pipe", "pipe", "inherit"]});
    for (const stream of [vm, vm.stdin, vm.stdout]) stream.on("error", fail);
    vm.once("exit", () => fail(new Error("Test guest exited")));
    const qmp = monitor(vm.stdout, vm.stdin);
    await qmp.start();
    // -S holds the virtual CPU until the serial receiver is ready.
    if (!serial) await bounded(once(server, "connection"), 5000, "Serial connection");
    const guest = {
      ...qmp, check, start:qmp.resume,
      mode: value => serial.write(value + "\n"),
      onBeat: callback => { listener = callback; },
    };
    const result = await exercise(guest);
    check();
    const audit = new Promise((resolve, reject) => {
      receiveAudit = resolve;
      rejectAudit = reject;
    });
    guest.mode("audit");
    const digest = await bounded(audit, 8000, "Reading back guest writes");
    check();
    assert.ok(digest === writes.digest("hex"), "In-guest file differs from observed writes");
    assert.equal(await qmp.status(), "running");
    console.log("Verified guest file against", written, "writes");
    return {...result, verifiedWrites:written, verifiedGuestFile:true};
  } finally {
    try {
      if (server.listening) server.close();
      serial?.destroy();
      if (vm?.pid && vm.exitCode === null && vm.signalCode === null) {
        const stop = once(vm, "exit");
        vm.kill("SIGKILL");
        await bounded(stop, 5000, "QEMU shutdown").catch(err => {
          console.error("Warning:", err.message);
        });
      }
    } finally {
      await rm(tmp, {recursive:true, force:true, maxRetries:3});
    }
  }
}

async function main([directory, executable, report, ...extra]) {
  if (!directory || extra.length || (process.platform === "win32" && !executable)) {
    throw new Error("Usage: node qemu.mjs IMAGE_DIRECTORY [EXACT_QEMU_EXECUTABLE] [REPORT_JSON_PATH] (explicit executable required on Windows)");
  }
  const binary = executable ? resolve(executable) : "qemu-system-x86_64";
  if (executable) assert.ok((await stat(binary)).isFile(), "Expected an executable file");
  const result = await run(resolve(directory), binary);
  if (report) {
    const summary = {host:process.platform, arch:process.arch, accelerator:"tcg", guest:"linux-x86_64", ...result};
    await writeFile(report, JSON.stringify(summary, null, 2) + "\n", {flag:"wx"});
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  main(process.argv.slice(2)).catch(error => {
    console.error(error.message);
    process.exitCode = 1;
  });
}
