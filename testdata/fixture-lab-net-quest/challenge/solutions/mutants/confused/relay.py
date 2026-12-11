#!/usr/bin/env python3
import socket
import threading


def relay(client):
    with client:
        line = client.makefile("rb").readline()
        try:
            with socket.create_connection(("server", 9000), timeout=3) as upstream:
                upstream.sendall(line)
                reply = upstream.makefile("rb").readline()
        except TimeoutError:
            reply = b"error: upstream timeout\n"
        except ConnectionRefusedError:
            reply = b"error: upstream timeout\n"
        client.sendall(reply)


listener = socket.create_server(("0.0.0.0", 8080))
while True:
    client, _ = listener.accept()
    threading.Thread(target=relay, args=(client,), daemon=True).start()
