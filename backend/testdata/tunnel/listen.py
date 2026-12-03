#!/usr/bin/env python3
"""Fake tunnel listener: listen.py PORT READY_LINE [LIFETIME_SECONDS]. Echoes what it receives."""
import socket, sys, threading, time, os

port, line = int(sys.argv[1]), sys.argv[2]
lifetime = float(sys.argv[3]) if len(sys.argv) > 3 else None
srv = socket.socket()
srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind(("127.0.0.1", port))
srv.listen(8)
print(line, flush=True)
if lifetime is not None:
    threading.Timer(lifetime, lambda: os._exit(1)).start()

def echo(c):
    try:
        while True:
            d = c.recv(4096)
            if not d:
                break
            c.sendall(d)
    finally:
        c.close()

while True:
    c, _ = srv.accept()
    threading.Thread(target=echo, args=(c,), daemon=True).start()
