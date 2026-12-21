// A pane owns one private stdin/stdout relay. Never replay a failed commit.
export function desktopInputChannel(connect) {
  let current, disposed = false;
  const unavailable = () => new Error("此实例的输入连接已变化，请重新点击输入框");
  const close = connection => {
    if (connection.closed) return;
    connection.closed = true;
    if (current === connection) current = undefined;
    const error = unavailable();
    for (const job of connection.jobs.splice(0)) { clearTimeout(job.timer); job.reject(error); }
    connection.socket.close();
  };
  const open = () => {
    const socket = connect();
    socket.binaryType = "arraybuffer";
    const connection = { socket, jobs: [], data: "", decoder: new TextDecoder("utf-8", { fatal: true }), closed: false };
    const flush = () => {
      if (disposed || connection.closed) return;
      try {
        for (const job of connection.jobs) {
          if (!job.sent) { socket.send(new TextEncoder().encode(job.line)); job.sent = true; }
        }
      } catch { close(connection); }
    };
    connection.flush = flush;
    socket.addEventListener("open", flush);
    socket.addEventListener("error", () => close(connection));
    socket.addEventListener("close", () => close(connection));
    socket.addEventListener("message", event => {
      if (connection.closed || disposed) return;
      try {
        connection.data += typeof event.data === "string" ? event.data : connection.decoder.decode(event.data, { stream: true });
        for (let end; (end = connection.data.indexOf("\n")) >= 0;) {
          if (end > 32768 || !connection.jobs[0]?.sent) throw unavailable();
          const value = JSON.parse(connection.data.slice(0, end));
          // Keep the job in the queue until the reply can settle it safely.
          if (!value || typeof value !== "object" || Array.isArray(value)) throw unavailable();
          if ("error" in value) {
            if (typeof value.error !== "string" || !value.error) throw unavailable();
          } else if (typeof value.available !== "boolean") throw unavailable();
          connection.data = connection.data.slice(end + 1);
          const job = connection.jobs.shift();
          clearTimeout(job.timer);
          if (value.error) job.reject(new Error(value.error));
          else job.resolve(value);
        }
        // A partial response with no matching request must not be saved for
        // the next keystroke. Do not expose parser errors containing relay data.
        if (connection.data.length > 32768 || (connection.data && !connection.jobs[0]?.sent)) throw unavailable();
      } catch { close(connection); }
    });
    return connection;
  };
  return {
    request(value) {
      if (disposed) return Promise.reject(unavailable());
      return new Promise((resolve, reject) => {
        const line = JSON.stringify(value) + "\n";
        if (new TextEncoder().encode(line).length > 32768) { reject(new Error("输入内容过长")); return; }
        // A socket can be closing before its close event arrives.
        if (current && current.socket.readyState >= 2) close(current);
        const connection = current || (current = open());
        connection.jobs.push({ line, resolve, reject, timer: setTimeout(() => close(connection), 5000) });
        if (connection.socket.readyState === 1) connection.flush();
      });
    },
    dispose() { disposed = true; if (current) close(current); },
  };
}
