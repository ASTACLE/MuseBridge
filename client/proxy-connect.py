#!/usr/bin/env python3
"""ProxyCommand helper: tunnel stdin/stdout through the runtime proxy (port 3130 = Tailscale).
Usage: proxy-connect.py <host> <port>
Reads HTTPS_PROXY from the environment; never takes credentials on the command line.
"""
import base64
import os
import select
import socket
import sys
from urllib.parse import urlparse


def main() -> int:
    if len(sys.argv) != 3:
        print("usage: proxy-connect.py <host> <port>", file=sys.stderr)
        return 2
    target_host, target_port = sys.argv[1], int(sys.argv[2])

    raw = os.environ.get("HTTPS_PROXY") or os.environ.get("https_proxy") or ""
    if not raw:
        print("HTTPS_PROXY not set", file=sys.stderr)
        return 2
    # Same proxy, port 3130 selects Tailscale.
    u = urlparse(raw)
    proxy_host = u.hostname
    proxy_port = 3130

    sock = socket.create_connection((proxy_host, proxy_port), timeout=30)
    req = f"CONNECT {target_host}:{target_port} HTTP/1.1\r\nHost: {target_host}:{target_port}\r\n"
    if u.username:
        cred = f"{u.username}:{u.password or ''}".encode()
        req += "Proxy-Authorization: Basic " + base64.b64encode(cred).decode() + "\r\n"
    req += "\r\n"
    sock.sendall(req.encode())

    # Read response headers.
    buf = b""
    while b"\r\n\r\n" not in buf:
        chunk = sock.recv(4096)
        if not chunk:
            print("proxy closed during CONNECT", file=sys.stderr)
            return 1
        buf += chunk
    head, _, rest = buf.partition(b"\r\n\r\n")
    status_line = head.split(b"\r\n", 1)[0].decode(errors="replace")
    if " 200" not in status_line:
        print(f"proxy CONNECT failed: {status_line}", file=sys.stderr)
        return 1
    if rest:
        os.write(1, rest)

    sock.setblocking(False)
    stdin_fd = sys.stdin.buffer.fileno()
    os.set_blocking(stdin_fd, False)

    def send_all(data: bytes) -> None:
        # Non-blocking socket: sendall() raises BlockingIOError once the
        # send buffer fills (slow relay path). Wait for writability and
        # resume instead of crashing the tunnel.
        view = memoryview(data)
        while view:
            try:
                n = sock.send(view)
                view = view[n:]
            except BlockingIOError:
                select.select([], [sock], [], 60)
            except InterruptedError:
                continue

    def write_all(data: bytes) -> None:
        view = memoryview(data)
        while view:
            try:
                n = os.write(1, view)
                view = view[n:]
            except BlockingIOError:
                select.select([], [1], [], 60)
            except InterruptedError:
                continue

    while True:
        r, _, _ = select.select([sock, stdin_fd], [], [], 60)
        if not r:
            continue
        if sock in r:
            try:
                data = sock.recv(65536)
            except BlockingIOError:
                data = b""
                continue
            if not data:
                return 0
            write_all(data)
        if stdin_fd in r:
            try:
                data = os.read(stdin_fd, 65536)
            except BlockingIOError:
                continue
            if not data:
                try:
                    sock.shutdown(socket.SHUT_WR)
                except OSError:
                    pass
                return 0
            send_all(data)


if __name__ == "__main__":
    raise SystemExit(main())
