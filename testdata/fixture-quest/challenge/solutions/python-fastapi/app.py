import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

count = 0
lock = threading.Lock()


class Handler(BaseHTTPRequestHandler):
    def reply(self, status, body, content_type):
        data = body.encode()
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def reply_count(self):
        self.reply(200, json.dumps({"count": count}), "application/json")

    def do_GET(self):
        if self.path == "/health":
            self.reply(200, "ok", "text/plain")
        elif self.path == "/count":
            with lock:
                self.reply_count()
        else:
            self.send_error(404)

    def do_POST(self):
        global count
        if self.path == "/hit":
            with lock:
                count += 1
                self.reply_count()
        else:
            self.send_error(404)


ThreadingHTTPServer(("0.0.0.0", 8000), Handler).serve_forever()
