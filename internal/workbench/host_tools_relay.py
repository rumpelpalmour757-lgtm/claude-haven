# Carries MCP messages between stdin/stdout and an HTTP MCP server, for
# clients that can only start a server as a local program.
# Usage: relay.py <endpoint.json>, a file holding {"url": ..., "headers": {...}}.
import http.client
import json
import sys
import threading
import urllib.error
import urllib.request


class Relay:
    def __init__(self, endpoint, output):
        self.url = endpoint["url"]
        self.headers = dict(endpoint.get("headers") or {})
        self.output = output
        self.lock = threading.Lock()
        self.session = None
        self.version = None

    def write(self, message):
        with self.lock:
            self.output.write(json.dumps(message, separators=(",", ":")) + "\n")
            self.output.flush()

    def send(self, message):
        headers = dict(self.headers)
        headers["Content-Type"] = "application/json"
        headers["Accept"] = "application/json, text/event-stream"
        if self.session:
            headers["Mcp-Session-Id"] = self.session
        if self.version:
            headers["MCP-Protocol-Version"] = self.version
        pending = isinstance(message, dict) and "method" in message and "id" in message
        try:
            request = urllib.request.Request(self.url, json.dumps(message).encode(), headers, method="POST")
            # A tool call may run for a long time; the server ends it.
            with urllib.request.urlopen(request, timeout=None) as response:
                self.session = response.headers.get("Mcp-Session-Id") or self.session
                # The HTTP response to a client notification or response is
                # an acknowledgement, never a reply to another pending call.
                if not pending:
                    return
                kind = response.headers.get_content_type()
                if kind == "text/event-stream":
                    replies = events(response)
                elif kind == "application/json":
                    replies = (json.loads(response.read()),)
                else:
                    raise ValueError("unexpected response content type")
                for reply in replies:
                    if not isinstance(reply, dict) or reply.get("jsonrpc") != "2.0":
                        continue
                    # Server requests and notifications are independent of
                    # the reply, even when a server request uses the same ID.
                    if "method" in reply:
                        if isinstance(reply["method"], str) and "result" not in reply and "error" not in reply:
                            self.write(reply)
                    elif pending and matches_response(reply, message["id"]):
                        pending = False
                        self.deliver(reply)
                if pending:
                    raise ValueError("response ended without a matching reply")
        except (http.client.HTTPException, urllib.error.URLError, OSError, ValueError) as error:
            if pending:
                self.fail(message, error)

    def deliver(self, reply):
        result = reply.get("result") if isinstance(reply, dict) else None
        if isinstance(result, dict) and "protocolVersion" in result:
            self.version = result["protocolVersion"]
        self.write(reply)

    def fail(self, message, error):
        reason = getattr(error, "reason", None) or error
        self.write({"jsonrpc": "2.0", "id": message["id"], "error": {"code": -32000, "message": "server unavailable: %s" % reason}})


def matches_response(reply, request_id):
    # JSON booleans compare equal to integer IDs 0 and 1 in Python.
    if "id" not in reply or type(reply["id"]) is not type(request_id) or reply["id"] != request_id:
        return False
    if "result" in reply:
        return "error" not in reply
    error = reply.get("error")
    return (isinstance(error, dict) and type(error.get("code")) is int
            and isinstance(error.get("message"), str))


def events(response):
    """Yields the JSON message of each server-sent event."""
    data = []
    for raw in response:
        line = raw.decode("utf-8").rstrip("\r\n")
        if line.startswith("data:"):
            data.append(line[5:].lstrip(" "))
        elif line == "" and data:
            text, data = "\n".join(data), []
            if text:
                yield json.loads(text)
    if data and "".join(data):
        yield json.loads("\n".join(data))


def serve(endpoint, lines, output):
    relay = Relay(endpoint, output)
    workers = []
    for line in lines:
        line = line.strip()
        if not line:
            continue
        try:
            message = json.loads(line)
        except ValueError:
            continue
        if isinstance(message, dict) and message.get("method") == "initialize":
            # Later messages need the session this one opens.
            relay.send(message)
            continue
        worker = threading.Thread(target=relay.send, args=(message,), daemon=True)
        worker.start()
        workers.append(worker)
    for worker in workers:
        worker.join()


if __name__ == "__main__":
    with open(sys.argv[1], encoding="utf-8") as source:
        serve(json.load(source), sys.stdin, sys.stdout)
