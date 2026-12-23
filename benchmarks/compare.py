"""Compare standalone aria2 to Haul on a controlled, rate-limited local server."""
import http.server
import json
import os
from pathlib import Path
import socket
import statistics
import subprocess
import sys
import tempfile
import threading
import time

SIZE = 128 * 1024**2
BLOCK = bytes(65536)


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_HEAD(self):
        self.headers_for_range()

    def headers_for_range(self):
        offset, _, end = self.headers.get("Range", "bytes=0-").split("=")[1].partition("-")
        offset, end = int(offset), int(end or SIZE - 1)
        self.send_response(206 if "Range" in self.headers else 200)
        if "Range" in self.headers:
            self.send_header("Content-Range", f"bytes {offset}-{end}/{SIZE}")
        self.send_header("Content-Length", str(end + 1 - offset))
        self.send_header("Accept-Ranges", "bytes")
        self.send_header("ETag", '"benchmark"')
        self.end_headers()
        return end + 1 - offset

    def do_GET(self):
        remaining = self.headers_for_range()
        try:
            while remaining:
                chunk = BLOCK[:remaining]
                self.wfile.write(chunk)
                time.sleep(.007)
                remaining -= len(chunk)
        except (BrokenPipeError, ConnectionResetError):
            pass


def stats(process):
    fields = Path(f"/proc/{process.pid}/stat").read_text().split()
    return (int(fields[13]) + int(fields[14])) / os.sysconf("SC_CLK_TCK"), int(fields[23]) / 256


def compare(root, binary, url):
    env = os.environ.copy()
    for key in ("XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR"):
        env[key] = str(root)
    (root / "haul").mkdir()
    (root / "haul/config.toml").write_text('[desktop]\ntray = false\nnotifications = false\n')
    sock = root / "haul/daemon.sock"
    daemon = subprocess.Popen([binary, "daemon"], env=env)
    try:
        time.sleep(1)
        cpu0, _ = stats(daemon)
        time.sleep(5)
        cpu1, rss = stats(daemon)
        print(f"Idle daemon: {rss:.1f} MiB RSS, {(cpu1 - cpu0) * 20:.2f}% CPU")
        direct, managed = [], []
        for i in range(3):
            start = time.monotonic()
            subprocess.run(["aria2c", "--no-conf", "-x8", "-s8", "-k8M",
                            "--file-allocation=none", "--disk-cache=8M",
                            "--quiet", "-d", root, "-o", "baseline", url], check=True)
            direct.append(128 / (time.monotonic() - start))
            assert (root / "baseline").stat().st_size == SIZE
            (root / "baseline").unlink()
            name = f"test-{i}"
            start = time.monotonic()
            with socket.socket(socket.AF_UNIX) as client:
                client.connect(str(sock))
                client.settimeout(10)
                data = {"Version": 1, "Op": "add", "Directory": str(root), "URLs": [url + name]}
                client.sendall(json.dumps(data).encode() + b"\n")
                assert json.loads(client.makefile().readline()).get("IDs")
            while not (root / name).exists():
                if time.monotonic() - start > 20:
                    raise TimeoutError("Haul transfer failed")
                time.sleep(.005)
            managed.append(128 / (time.monotonic() - start))
            assert (root / name).stat().st_size == SIZE
            (root / name).unlink()
        d, m = statistics.median(direct), statistics.median(managed)
        print(f"Median: aria2 {d:.2f} MiB/s, Haul {m:.2f} MiB/s, ratio {m / d:.1%}")
    finally:
        daemon.terminate()
        daemon.wait(timeout=15)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp, http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        compare(Path(tmp), sys.argv[1], f"http://127.0.0.1:{server.server_port}/")
