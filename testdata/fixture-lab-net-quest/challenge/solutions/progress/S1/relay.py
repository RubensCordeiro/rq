#!/usr/bin/env python3
import socket
import threading


def relay(client):
    with client:
        line = client.makefile("rb").readline()
        with socket.create_connection(("server", 9000)) as upstream:
            upstream.sendall(line)
            client.sendall(upstream.makefile("rb").readline())


listener = socket.create_server(("0.0.0.0", 8080))
while True:
    client, _ = listener.accept()
    threading.Thread(target=relay, args=(client,), daemon=True).start()
