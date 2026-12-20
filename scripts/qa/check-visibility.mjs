// Same freshly built UI as the comparison. Serve only loopback static assets.
import http from 'node:http';
import { readFile } from 'node:fs/promises';
import { extname, resolve, sep } from 'node:path';

const base = resolve("haven/internal/workbench/web");
const types = {".html":"text/html", ".js":"text/javascript", ".mjs":"text/javascript", ".css":"text/css", ".svg":"image/svg+xml", ".wasm":"application/wasm"};
const server = http.createServer(async (req,res) => {
  try {
    const p = new URL(req.url,"http://127.0.0.1").pathname;
    const file = resolve(base, "." + (p === "/" ? "/index.html" : decodeURIComponent(p)));
    if (req.method !== "GET" || !file.startsWith(base+sep)) throw Error("bad request");
    const body = await readFile(file);
    res.writeHead(200, {"Content-Type":types[extname(file)]??"application/octet-stream"});
    res.end(body);
  } catch { res.writeHead(404).end(); }
});
await new Promise(done => server.listen(0, "127.0.0.1", done));
process.env.CAGE_UI_URL = "http://127.0.0.1:" + server.address().port;
try {
  await import("../../../haven/ui/scripts/remote-visibility-smoke.mjs");
} finally {
  server.close();
  server.closeAllConnections();
}
