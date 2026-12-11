import json
import os
import socketserver
import threading
import time

with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "config.json")) as f:
    CONFIG = json.load(f)
BUG = CONFIG["bug"]
PORT = CONFIG["port"]

lock = threading.Lock()
state = {"silenced": False, "first": None}


def router():
    try:
        with open(CONFIG["rules"]) as f:
            rules = f.read()
    except FileNotFoundError:
        return ""
    if "DROP" in rules:
        return "silence"
    if "REJECT" in rules:
        return "refuse"
    return ""


def ask_server(line):
    if BUG != "never_asks":
        with lock:
            with open(CONFIG["count"]) as f:
                n = int(f.read())
            with open(CONFIG["count"], "w") as f:
                f.write(f"{n + 1}\n")
    return line.upper()


class Line(socketserver.StreamRequestHandler):
    def handle(self):
        line = self.rfile.readline()
        if not line:
            return
        way = router()
        if way == "silence" or (BUG == "sticky_silence" and state["silenced"]):
            state["silenced"] = True
            if BUG == "waits_on_silence":
                time.sleep(10)
            time.sleep(0.2)
            text = b"error: upstream refused\n" if BUG == "refused_on_silence" else b"error: upstream timeout\n"
            self.wfile.write(text)
            if BUG == "keeps_open":
                self.wfile.flush()
                time.sleep(10)
            return
        if way == "refuse":
            if BUG == "slow_refusal":
                time.sleep(2)
            self.wfile.write(b"error: upstream refused\n")
            return
        answer = ask_server(line)
        if BUG == "first_answer":
            with lock:
                state["first"] = state["first"] or answer
                answer = state["first"]
        self.wfile.write(answer)


class Datagram(socketserver.BaseRequestHandler):
    def handle(self):
        data, sock = self.request
        sock.sendto(data if BUG == "udp_unchanged" else data.upper(), self.client_address)


class TCPServer(socketserver.ThreadingTCPServer):
    daemon_threads = True
    allow_reuse_address = True


if BUG == "never_listens":
    time.sleep(60)
if BUG == "second_port":
    threading.Thread(target=TCPServer(("127.0.0.1", PORT + 5), Line).serve_forever, daemon=True).start()
threading.Thread(target=socketserver.UDPServer(("127.0.0.1", PORT + 1), Datagram).serve_forever, daemon=True).start()
TCPServer(("127.0.0.1", PORT), Line).serve_forever()
