"""Haven Local 0.5.0 single-use companion for two authorized, isolated lab machines."""
import hashlib
import hmac
import ipaddress
import secrets
import select
import socket
import sys
import time

PORT = 47631
PRIVATE = tuple(map(ipaddress.ip_network, ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7")))
LIFETIME = 240


def pair(local, remote):
    if "%" in local + remote or "/" not in local:
        raise ValueError
    iface = ipaddress.ip_interface(local)
    client = ipaddress.ip_address(remote)
    subnet = iface.network
    if not any(subnet.version == n.version and subnet.subnet_of(n) for n in PRIVATE):
        raise ValueError
    if client not in subnet or client == iface.ip or subnet.num_addresses < 4:
        raise ValueError
    for addr in (client, iface.ip):
        if addr == subnet.network_address:
            raise ValueError
        if addr.version == 4 and (addr == subnet.broadcast_address or addr.packed[-1] in (0, 255)):
            raise ValueError
    return iface.ip, client


def tag(key, role, data):
    return hmac.new(key, b"HL1" + role + data, hashlib.sha256).digest()


def answer(key, packet, stages, used):
    if len(packet) != 49 or packet[:1] not in stages or packet[:1] in used:
        return None
    if not hmac.compare_digest(packet[17:], tag(key, b"Q", packet[:17])):
        return None
    # Exactly one fixed-size, domain-separated authenticator per stage.
    used.add(packet[:1])
    return tag(key, b"A", packet)


def listener(ip, kind):
    family = socket.AF_INET6 if ip.version == 6 else socket.AF_INET
    sock = socket.socket(family, kind)
    try:
        if hasattr(socket, "SO_EXCLUSIVEADDRUSE"):
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_EXCLUSIVEADDRUSE, 1)
        if family == socket.AF_INET6:
            sock.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
        sock.bind((str(ip), PORT))
        sock.setblocking(False)
        if kind == socket.SOCK_STREAM:
            sock.listen(2)
        return sock
    except BaseException:
        sock.close()
        raise


def serve(tcp, udp, peer, key):
    wall, tick = time.time(), time.monotonic()
    expiry = tick + LIFETIME

    def valid():
        elapsed = time.monotonic() - tick
        age = time.time() - wall
        return 0 <= elapsed < LIFETIME and 0 <= age < LIFETIME and abs(elapsed - age) < 5
    used = set()
    channels = {}
    old = None

    def drop(sock):
        channels.pop(sock, None)
        sock.close()

    try:
        while valid() and len(used) < 5:
            now = time.monotonic()
            for sock, (_, deadline) in list(channels.items()):
                if deadline <= now:
                    drop(sock)
            ready, _, _ = select.select([tcp, udp, *channels], [], [], min(1, max(0, expiry - now)))
            for sock in ready:
                if not valid():
                    return
                if sock is tcp:
                    try:
                        conn, sender = tcp.accept()
                    except (BlockingIOError, InterruptedError, ConnectionAbortedError):
                        continue
                    if ipaddress.ip_address(sender[0]) != peer or len(channels) >= 2:
                        conn.close()
                        continue
                    try:
                        conn.setblocking(False)
                    except OSError:
                        conn.close()
                        continue
                    channels[conn] = (bytearray(), time.monotonic() + 4)
                elif sock is udp:
                    try:
                        packet, sender = udp.recvfrom(50)
                    except (BlockingIOError, InterruptedError, ConnectionResetError):
                        continue
                    if ipaddress.ip_address(sender[0]) != peer or b"B" not in used:
                        continue
                    response = answer(key, packet, b"U" if b"D" in used else b"D", used)
                    if response:
                        udp.sendto(response, sender)
                else:
                    buf, _ = channels[sock]
                    try:
                        fragment = sock.recv(50 - len(buf))
                        if not fragment:
                            drop(sock)
                            continue
                        buf.extend(fragment)
                        if len(buf) < 49:
                            continue
                        if b"B" not in used:
                            stage = b"B"
                        elif b"D" not in used:
                            stage = b""
                        else:
                            stage = b"R" if sock is old else b"N"
                        response = answer(key, bytes(buf), stage, used)
                        if response is None:
                            drop(sock)
                            continue
                        sock.settimeout(max(.001, min(1, expiry - time.monotonic())))
                        sock.sendall(response)
                        if stage == b"B":
                            old = sock
                            sock.setblocking(False)
                            channels[sock] = (bytearray(), expiry)
                        else:
                            drop(sock)
                    except OSError:
                        drop(sock)
    finally:
        for sock in list(channels):
            drop(sock)


def self_test():
    def check(condition):
        if not condition:
            raise AssertionError("offline authentication test")
    for local, remote in (("192.168.7.1/24", "192.168.7.2"), ("fd19::1/64", "fd19::2")):
        pair(local, remote)
    for local, remote in (("0.0.0.0/0", "10.0.0.2"), ("127.0.0.1/24", "127.0.0.2"),
                          ("192.168.7.1/25", "192.168.7.127"), ("fd19::1/64", "fd20::1"),
                          ("172.16.0.2/12", "172.16.0.2"), ("10.0.0.2/8", "10.0.0.3/8")):
        try:
            pair(local, remote)
        except ValueError:
            continue
        raise AssertionError("invalid address accepted")
    key = bytes(range(16))
    for stage in (b"B", b"D", b"R", b"N", b"U"):
        used = set()
        nonce = stage + bytes(range(16))
        packet = nonce + tag(key, b"Q", nonce)
        for bad in (packet[:-1], packet + b"x", packet[:17] + bytes(32)):
            check(answer(key, bad, stage, used) is None)
        check(answer(bytes(16), packet, stage, used) is None)
        check(answer(key, packet, b"X", used) is None)
        check(not used)
        check(answer(key, packet, b"", used) is None)
        check(answer(key, packet, stage, used) == tag(key, b"A", packet))
        check(answer(key, packet, stage, used) is None)
    print("PASS lab address scope, authentication and replay checks (offline)")


def main():
    # Pipes can default to a legacy Windows code page such as CP950. Only
    # diagnostics and the offline self-test may be printed without a terminal.
    if not sys.stdout.isatty() and hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    if sys.argv[1:] == ["--self-test"]:
        self_test()
        return 0
    if len(sys.argv) != 1 or not sys.stdin.isatty() or not sys.stdout.isatty():
        print("请从本机交互终端单独运行。")
        return 2
    try:
        print("仅在自管隔离局域网中使用。限两台授权测试机，不更改防火墙或网络设置。")
        ip, peer = pair(input("第二台应答机本机私有地址和前缀长度（如 192.168.7.2/24）› ").strip(),
                        input("运行 Haven 的测试机私有单地址 › ").strip())
        print(f"本机 {ip}  ·  只接受 {peer} 的认证请求  ·  TCP 和 UDP 端口 {PORT}")
        if input("确认两台设备已获授权，临时监听最多 4 分钟？输入 1 启动 › ").strip() != "1":
            return 0
        key = secrets.token_bytes(16)
        with listener(ip, socket.SOCK_STREAM) as tcp, listener(ip, socket.SOCK_DGRAM) as udp:
            print("本轮配对码只在此显示一次。不要发送给他人，结束后关闭终端。")
            print(key.hex(), flush=True)
            serve(tcp, udp, peer, key)
        print("本轮监听已结束。请在 Haven 一侧核对。结束、超时或没有应答不能证明阻断。")
        return 0
    except (KeyboardInterrupt, EOFError):
        print("已取消。")
        return 1
    except (OSError, ValueError, OverflowError):
        print("未完成。请检查本机地址、子网、配对设备和端口可用性。")
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
