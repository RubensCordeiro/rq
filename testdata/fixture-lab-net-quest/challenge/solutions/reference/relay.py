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
            reply = b"error: upstream refused\n"
        client.sendall(reply)


def datagrams():
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    sock.bind(("0.0.0.0", 8081))
    while True:
        data, sender = sock.recvfrom(2048)
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as upstream:
            upstream.settimeout(3)
            upstream.sendto(data, ("server", 9001))
            try:
                sock.sendto(upstream.recvfrom(2048)[0], sender)
            except TimeoutError:
                pass


threading.Thread(target=datagrams, daemon=True).start()
listener = socket.create_server(("0.0.0.0", 8080))
while True:
    client, _ = listener.accept()
    threading.Thread(target=relay, args=(client,), daemon=True).start()
