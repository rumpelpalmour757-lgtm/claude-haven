// Run leak-check.html in a real Chrome or Edge on a GitHub Windows runner and read what it shows.
// Usage: node leak_check_live.mjs chrome|edge
// Uses the browser's own debugging protocol, so nothing has to be installed. Addresses are masked.
// The step that applies the page's own "how to switch it off" command changes the current user's
// browser policy and takes it back, so do not run this on a computer you care about.
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

const name = process.argv[2];
const programs = process.env.ProgramFiles, programs86 = process.env["ProgramFiles(x86)"];
const places = {
  chrome: [join(programs, "Google/Chrome/Application/chrome.exe"), join(programs86, "Google/Chrome/Application/chrome.exe")],
  edge: [join(programs86, "Microsoft/Edge/Application/msedge.exe"), join(programs, "Microsoft/Edge/Application/msedge.exe")],
};
const exe = places[name].find(existsSync);
const page = resolve("leak-check.html");
const html = readFileSync(page, "utf8");
// Short forms such as 2600::1 count too; a clock time has two single colons and stays.
const mask = (text) => text.replace(/\d+\.\d+\.\d+\.\d+/g, (ip) => (ip === "203.0.113.9" ? ip : "x.x.x.x"))
  .replace(/[0-9a-f:]*(?:::|(?::[0-9a-f]{1,4}){3})[0-9a-f:]*/gi, "x~x");
const sleep = (ms) => new Promise((done) => setTimeout(done, ms));
let failed = 0;
function check(title, ok, detail) {
  if (!ok) failed += 1;
  console.log(`[${ok ? "PASS" : "FAIL"}] ${name}: ${title} -- ${mask(detail)}`);
}

async function withPage(work, { fakeExit, noStun } = {}) {
  const profile = mkdtempSync(join(tmpdir(), "leak-"));
  const port = 9300 + Math.floor(Math.random() * 500);
  const child = spawn(exe, ["--headless=new", `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`,
    "--no-first-run", "--no-default-browser-check",
    ...(noStun ? ["--host-resolver-rules=MAP stun.* ~NOTFOUND"] : []), pathToFileURL(page).href], { stdio: "ignore" });
  try {
    let target;
    for (let i = 0; i < 60 && !target; i++) {
      await sleep(500);
      try {
        target = (await (await fetch(`http://127.0.0.1:${port}/json`)).json()).find((t) => t.url.endsWith("leak-check.html"));
      } catch { /* not listening yet */ }
    }
    if (!target) throw new Error("the browser did not open the page");
    const socket = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((done, bad) => { socket.onopen = done; socket.onerror = bad; });
    let id = 0;
    const waiting = new Map();
    const send = (method, params = {}) => new Promise((done) => { waiting.set(++id, done); socket.send(JSON.stringify({ id, method, params })); });
    socket.onmessage = ({ data }) => {
      const message = JSON.parse(data);
      if (message.id) { waiting.get(message.id)?.(message.result); waiting.delete(message.id); }
      if (message.method === "Fetch.requestPaused") {
        send("Fetch.fulfillRequest", { requestId: message.params.requestId, responseCode: 200,
          responseHeaders: [{ name: "Access-Control-Allow-Origin", value: "*" }], body: Buffer.from(fakeExit).toString("base64") });
      }
    };
    if (fakeExit) await send("Fetch.enable", { patterns: [{ urlPattern: "https://api*.ipify.org/*" }, { urlPattern: "https://ipv*.icanhazip.com/*" }] });
    const read = async (expression) => {
      const reply = await send("Runtime.evaluate", { expression, returnByValue: true });
      if (!reply?.result || reply.exceptionDetails) throw new Error(`the page could not answer: ${mask(expression)} ${mask(JSON.stringify(reply?.exceptionDetails ?? null))}`);
      return reply.result.value;
    };
    const until = async (expression, what) => {
      let last = "";
      for (let i = 0; i < 80; i++) {
        try { if ((await read(expression)) === true) return; last = ""; } catch (error) { last = error.message; }
        await sleep(500);
      }
      throw new Error(`waited too long: ${what}. ${last}`);
    };
    // The page is listed before its script has run; a click that early does nothing.
    await until("location.href.endsWith('leak-check.html') && document.readyState === 'complete' && typeof document.getElementById('run')?.onclick === 'function'", "the page to load");
    const press = async (button) => {
      await read(`document.getElementById("${button}").click()`);
      await until(`!document.getElementById("run").disabled && ${button === "run" ? 'document.querySelectorAll("#results .card strong").length > 1' : 'document.getElementById("saved").textContent !== ""'}`, `the result of "${button}"`);
    };
    const look = async () => JSON.parse(await read(`JSON.stringify({
      cards: [...document.querySelectorAll("#results .card strong")].map((x) => x.parentElement.className.replace("card ", "") + ":" + x.textContent),
      rows: Object.fromEntries([...document.querySelectorAll("#results dt")].map((x) => [x.textContent, x.nextSibling.textContent])),
      saved: document.getElementById("saved").textContent })`));
    await work({ press, look });
    socket.close();
  } finally {
    child.kill();
    await sleep(1500);
  }
}
const all = (result) => JSON.stringify(result);

await withPage(async ({ press, look }) => {
  await press("run");
  let seen = await look();
  const web = seen.rows["网页 IPv4"], rtc = seen.rows["WebRTC IPv4"];
  check("the page finds the exit address of web traffic", web !== "没查到", all(seen));
  check("the page finds the address WebRTC shows", rtc !== "没查到", all(seen));
  console.log(`web and WebRTC IPv4 are ${web === rtc ? "the same" : "different"} on this runner`);
  await press("remember");
  await press("run");
  seen = await look();
  check("no proxy, real address saved: both are reported as the real address",
    seen.cards.includes("bad:网页流量没走代理，露出了真实 IP") && (web !== rtc || seen.cards.includes("bad:WebRTC 露出了真实 IP")), all(seen));
});
await withPage(async ({ press, look }) => {
  await press("run");
  const seen = await look();
  check("web traffic through another exit (simulated), WebRTC direct: reported as a leak", seen.cards[0] === "bad:WebRTC 走了另一条路", all(seen));
}, { fakeExit: "203.0.113.9" });

await withPage(async ({ press, look }) => {
  await press("run");
  const seen = await look();
  check("no STUN server can be reached: said to be unknown, never safe", seen.cards.includes("warn:WebRTC 没测到，无法判断") && seen.rows["WebRTC IPv4"] === "没查到", all(seen));
}, { fakeExit: "203.0.113.9", noStun: true });

// Apply the page's own instructions, exactly as printed, and see whether the leak is gone.
const commands = [...html.matchAll(/<pre>(reg [^<]+)<\/pre>/g)].map((m) => m[1]).filter((c) => c.includes(name === "chrome" ? "Google\\Chrome" : "Microsoft\\Edge"));
if (commands.length !== 2) throw new Error("expected one command to apply and one to undo");
const run = (command) => execFileSync("powershell.exe", ["-NoProfile", "-Command", command], { stdio: "inherit" });
run(commands[0]);
try {
  await withPage(async ({ press, look }) => {
    await press("run");
    const seen = await look();
    check("after the printed command, WebRTC shows no public address", seen.cards.includes("good:WebRTC 没有露出公网 IP") && seen.rows["WebRTC IPv4"] === "没查到", all(seen));
  }, { fakeExit: "203.0.113.9" });
} finally {
  run(commands[1]);
}
await withPage(async ({ press, look }) => {
  await press("run");
  const seen = await look();
  check("after the printed undo command, WebRTC works as before", seen.rows["WebRTC IPv4"] !== "没查到", all(seen));
}, { fakeExit: "203.0.113.9" });
process.exit(failed ? 1 : 0);
