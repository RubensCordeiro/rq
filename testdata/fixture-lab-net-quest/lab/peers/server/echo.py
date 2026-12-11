import os
import socketserver
import threading

COUNT = "/run/echo/count"
lock = threading.Lock()
accepted = 0


def write_count(n):
    tmp = COUNT + ".tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write(f"{n}\n")
    os.replace(tmp, COUNT)


class Line(socketserver.StreamRequestHandler):
    def handle(self):
        global accepted
        with lock:
            accepted += 1
            write_count(accepted)
        self.wfile.write(self.rfile.readline().upper())


class Datagram(socketserver.BaseRequestHandler):
    def handle(self):
        data, sock = self.request
        sock.sendto(data.upper(), self.client_address)


class TCPServer(socketserver.ThreadingTCPServer):
    daemon_threads = True
    allow_reuse_address = True


os.makedirs(os.path.dirname(COUNT), mode=0o700, exist_ok=True)
write_count(0)
tcp = TCPServer(("0.0.0.0", 9000), Line)
threading.Thread(target=tcp.serve_forever, daemon=True).start()
socketserver.ThreadingUDPServer(("0.0.0.0", 9001), Datagram).serve_forever()
