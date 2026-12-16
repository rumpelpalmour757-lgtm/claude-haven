// The workbench entry the backend prints for the native client. The backend
// always listens on 127.0.0.1 (internal/workbench/control_port.go), and the
// client accepts only that numeric origin (valid_workbench in cage-desktop.c).
// This check mirrors the client so the smoke test cannot drift from either side.
// Errors never include the address: its fragment is the session token.
export function workbenchEntry(address, expectedPort = 0) {
  let url;
  try { url = new URL(address); } catch { url = undefined; }
  const port = url && url.port ? Number(url.port) : 0;
  if (!url || url.protocol !== 'http:' || url.hostname !== '127.0.0.1' || url.username || url.password ||
      port < 1024 || port > 65535 || (expectedPort && port !== expectedPort) || url.hash.length < 3)
    throw new Error('Backend returned an invalid loopback entry.');
  return url;
}
