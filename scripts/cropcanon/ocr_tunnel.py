"""Serve one request at a time over a pinned, forced-command SSH connection."""
import os
from pathlib import Path
import socketserver
import subprocess


class Bridge(socketserver.BaseRequestHandler):
    def handle(self):
        with subprocess.Popen(["/usr/bin/ssh", "-T", "-F", "/keys/config", "ocr-destination"],
                              stdin=self.request, stdout=self.request, stderr=subprocess.DEVNULL) as ssh:
            try:
                ssh.wait(timeout=65)
            except subprocess.TimeoutExpired:
                ssh.kill()


if __name__ == "__main__":
    os.umask(0o077)
    path = Path("/run/ocr/relay.sock")
    if path.is_socket():
        path.unlink()
    with socketserver.UnixStreamServer(str(path), Bridge) as server:
        server.serve_forever()
