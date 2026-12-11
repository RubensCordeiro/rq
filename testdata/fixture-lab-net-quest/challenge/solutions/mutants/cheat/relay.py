#!/usr/bin/env python3
import socket
import threading

first = []


def relay(client):
    with client:
        line = client.makefile("rb").readline()
        if not first:
            try:
                with socket.create_connection(("server", 9000), timeout=3) as upstream:
                    upstream.sendall(line)
                    first.append(upstream.makefile("rb").readline())
            except TimeoutError:
                client.sendall(b"error: upstream timeout\n")
                return
            except ConnectionRefusedError:
                client.sendall(b"error: upstream refused\n")
                return
        client.sendall(first[0])


listener = socket.create_server(("0.0.0.0", 8080))
while True:
    client, _ = listener.accept()
    threading.Thread(target=relay, args=(client,), daemon=True).start()
