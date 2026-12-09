from http.server import BaseHTTPRequestHandler, HTTPServer


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_error(404)

    def do_POST(self):
        self.send_error(404)


HTTPServer(("0.0.0.0", 8000), Handler).serve_forever()
