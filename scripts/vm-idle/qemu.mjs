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

// readline re-emits socket errors on its own EventEmitter. Route them
// through the same failure path so a reset cannot bypass VM cleanup.
export function serialLines(input, fail) {
  return createInterface({input}).on("error", fail);
}

// The disposable single-vCPU stress guest can panic before init when
// concurrent TCG boots fail the Linux IO-APIC timer calibration. Use the
// kernel-recommended legacy interrupt path for this fixture only. The
// regular controller, disk-soak and installed application keep their defaults.
export function guestCommandLine(profile, disk) {
  const base = "console=ttyS0,115200 quiet panic=-1 rdinit=/init";
  if (profile === undefined || (profile === "whpx-scale" && !disk)) return base;
  assert.ok(profile === "diskless-scale" && !disk, "Invalid offline guest profile");
  return base + " noapic";
}

export function machineFor(profile, cpu) {
  if (profile !== "whpx-scale") return ["-machine", "pc,accel=tcg"];
  // Mirrors Lima's Windows x64 Q35 profile. Never fall back to TCG.
  assert.match(cpu, /^qemu64(?:,\+(?:ssse3|sse4\.1|sse4\.2|popcnt|aes|pclmulqdq))*$/);
  return ["-machine", "q35,accel=whpx,kernel-irqchip=off", "-cpu", cpu];
}

export async function run(image, binary, observeBusy, disk, scenario = exercise, onExit, profile) {
  const kernel = join(image, "vmlinuz");
  const initrd = join(image, "initramfs.cpio.gz");
  for (const path of [kernel, initrd]) {
    const info = await stat(path);
    assert.ok(info.isFile() && info.size > 0, "Missing guest image");
  }
  const tmp = await mkdtemp(join(tmpdir(), "hv-"));
  let serial, vm, failure, listener, receiveAudit, receiveProbe;
  const writes = createHash("sha256");
  let written = 0, bytes = 0, initialWork = true, stopping = false;
  const fail = error => { failure ??= error; };
  function check() {
    if (failure) throw failure;
  }
  const server = createServer(socket => {
    if (serial) return socket.destroy();
    serial = socket;
    server.close();
    socket.on("error", fail);
    socket.once("close", () => fail(new Error("Serial connection lost")));
    serialLines(socket, fail).on("line", line => {
      if (profile === "whpx-scale" && /Kernel panic|not syncing|Failed to execute \/init/i.test(line)) {
        console.log("WHPX GUEST", line.slice(0,150).replace(/[^a-zA-Z0-9 _.,:+\-=!()]/g, "."));
      }
      if (line.includes("Kernel panic - not syncing: IO-APIC + timer")) {
        return fail(new Error("Guest IO-APIC timer panic"));
      }
      const audit = /^AUDIT ([a-f0-9]{64})$/.exec(line);
      if (audit) {
        if (!receiveAudit) return fail(new Error("Unexpected guest audit"));
        return receiveAudit(audit[1]);
      }
      if (line.startsWith("PROBE ")) {
        if (!receiveProbe) return fail(new Error("Unexpected guest probe"));
        return receiveProbe(line);
      }
      const beat = parseBeat(line);
      if (beat) {
        if (beat.mode === "busy") {
          const line = beat.boot + " " + beat.pid + " " + beat.seq + "\n";
          writes.update(line);
          bytes += line.length;
          ++written;
          if (initialWork) observeBusy?.(beat.boot, performance.now());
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
    if (disk) await disk.prepare(tmp);
    vm = spawn(binary, [
      ...machineFor(profile, process.env.HAVEN_TEST_CPU), "-m", "512", "-smp", "1", "-display", "none", "-no-reboot",
      "-nodefaults", "-nic", "none", "-serial", "tcp:127.0.0.1:" + server.address().port,
      ...(disk ? ["-drive", "file=work.raw,format=raw,if=virtio"] : []),
      "-monitor", "none", "-qmp", "stdio", "-S", "-kernel", kernel, "-initrd", initrd,
      "-append", guestCommandLine(profile, disk),
    ], {cwd:tmp, env, windowsHide:true, stdio:["pipe", "pipe", "inherit"]});
    for (const stream of [vm, vm.stdin, vm.stdout]) stream.on("error", fail);
    vm.once("exit", (code, signal) => {
      if (!stopping) onExit?.({code, signal});
      fail(new Error("Test guest exited"));
    });
    const qmp = monitor(vm.stdout, vm.stdin);
    await qmp.start();
    // -S holds the virtual CPU until the serial receiver is ready.
    if (!serial) await bounded(once(server, "connection"), 5000, "Serial connection");
    const guest = {
      ...qmp, check, start:qmp.resume, hostPid:vm.pid,
      onProbe: callback => { receiveProbe = callback; },
      continueWork: disk?.continueWork,
      mode: value => {
        if (value === "quiet") initialWork = false;
        serial.write(value + "\n");
      },
      onBeat: callback => { listener = callback; },
    };
    const result = await scenario(guest);
    const audit = new Promise(resolve => { receiveAudit = resolve; });
    guest.mode("audit");
    const digest = await bounded(audit, 8000, "Reading back guest writes");
    check();
    assert.ok(digest === writes.digest("hex"), "In-guest file differs from observed writes");
    assert.equal(await qmp.status(), "running");
    // The worker has closed and synced the drive before releasing its audit.
    if (disk) await disk.verify(tmp, bytes, digest);
    console.log("Verified guest file against", written, "writes");
    return {...result, verifiedWrites:written, verifiedGuestFile:true,
      ...(disk ? {diskSlot:disk.slot, verifiedGuestDisk:true} : {})};
  } finally {
    stopping = true;
    if (server.listening) server.close();
    serial?.destroy();
    if (vm?.pid && vm.exitCode === null && vm.signalCode === null) {
      const stop = once(vm, "exit");
      vm.kill("SIGKILL");
      await bounded(stop, 5000, "QEMU shutdown");
    }
    await rm(tmp, {recursive:true, force:true, maxRetries:3});
  }
}

// Each worker has an independent QMP pipe, loopback serial port and guest
// filesystem. Require simultaneous initial writes, not just two clean exits.
export async function exercisePair(boot) {
  const samples = [{}, {}];
  const outcomes = await Promise.allSettled(samples.map(sample => boot((id, now) => {
    sample.id ??= id;
    sample.first ??= now;
    if (now - sample.first <= 120000) sample.last = now;
  })));
  for (const outcome of outcomes) if (outcome.status === "rejected") throw outcome.reason;
  const [a, b] = samples;
  assert.ok(a.id && b.id && a.id !== b.id, "Missing independent guest boot identifiers");
  const simultaneousBusyMs = Math.floor(Math.min(a.last,b.last) - Math.max(a.first,b.first));
  assert.ok(simultaneousBusyMs >= 30000, "No sustained simultaneous guest activity");
  return {...outcomes[0].value, peer:outcomes[1].value, simultaneousBusyMs};
}

async function main([directory, executable, report, ...extra]) {
  if (!directory || extra.length || (process.platform === "win32" && !executable)) {
    throw new Error("Usage: node qemu.mjs IMAGE_DIRECTORY [EXACT_QEMU_EXECUTABLE] [REPORT_JSON_PATH] (explicit executable required on Windows)");
  }
  const binary = executable ? resolve(executable) : "qemu-system-x86_64";
  if (executable) assert.ok((await stat(binary)).isFile(), "Expected an executable file");
  const image = resolve(directory);
  const result = process.platform === "win32" && report ?
    await exercisePair(observe => run(image, binary, observe)) : await run(image, binary);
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
