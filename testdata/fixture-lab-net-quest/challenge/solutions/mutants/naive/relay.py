#!/usr/bin/env python3
import socket
import threading


def relay(client):
    with client:
        client.sendall(client.makefile("rb").readline().upper())


listener = socket.create_server(("0.0.0.0", 8080))
while True:
    client, _ = listener.accept()
    threading.Thread(target=relay, args=(client,), daemon=True).start()
