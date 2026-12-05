"""Local-only SMTP fixture; rejects the first recipient and captures later mail."""
import socketserver
import threading

class SMTPFixture:
    def __init__(self, enabled=True):
        self.enabled = enabled
        self.attempts = 0
        self.messages = []
        self.lock = threading.Lock()
        self.port = 0

    def __enter__(self):
        if not self.enabled:
            return self
        fixture = self
        class Handler(socketserver.StreamRequestHandler):
            def handle(self):
                self.connection.settimeout(25)
                self.wfile.write(b'220 local test SMTP\r\n')
                while True:
                    line = self.rfile.readline(8192)
                    if not line:
                        return
                    command = line.split(b' ', 1)[0].strip().upper()
                    if command in (b'EHLO', b'HELO', b'MAIL'):
                        self.wfile.write(b'250 ok\r\n')
                    elif command == b'RCPT':
                        with fixture.lock:
                            fixture.attempts += 1
                            first = fixture.attempts == 1
                        self.wfile.write(b'451 temporary test failure\r\n' if first else b'250 ok\r\n')
                    elif command == b'DATA':
                        self.wfile.write(b'354 send data\r\n')
                        body = bytearray()
                        while True:
                            chunk = self.rfile.readline(8192)
                            if not chunk or chunk == b'.\r\n':
                                break
                            body.extend(chunk)
                        with fixture.lock:
                            fixture.messages.append(bytes(body))
                        self.wfile.write(b'250 accepted\r\n')
                    elif command == b'QUIT':
                        self.wfile.write(b'221 bye\r\n')
                        return
                    else:
                        self.wfile.write(b'500 unsupported\r\n')
        self.server = socketserver.ThreadingTCPServer(('127.0.0.1', 0), Handler)
        self.server.daemon_threads = True
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        return self

    def __exit__(self, *args):
        if self.enabled:
            self.server.shutdown()
            self.server.server_close()
            self.thread.join(timeout=5)
