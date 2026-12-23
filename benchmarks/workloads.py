"""Repeatable loopback matrix. Optional HGET points to the reference CLI."""
import hashlib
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

MIB = 1 << 20
DATA = bytes(range(251)) * ((128 * MIB // 251) + 1)
LOCK = threading.Lock()


class Server(http.server.ThreadingHTTPServer):
    request_queue_size = 64


class Origin(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def headers_for_data(self):
        size = self.server.size
        spec = self.headers.get("Range", "bytes=0-")
        first, last = spec.removeprefix("bytes=").split("-")
        start, end = int(first), int(last or size - 1)
        if self.server.mode == "latency":
            time.sleep(.08)
        if "Range" in self.headers:
            self.send_response(206)
            self.send_header("Content-Range", f"bytes {start}-{end}/{size}")
        else:
            self.send_response(200)
        self.send_header("Accept-Ranges", "bytes")
        self.send_header("Content-Length", str(end-start+1))
        self.send_header("ETag", '"test"')
        self.end_headers()
        return start, end + 1

    def do_HEAD(self):
        self.headers_for_data()

    def do_GET(self):
        server = self.server
        with LOCK:
            server.requests += 1
            slow = server.requests == 1
        try:
            start, end = self.headers_for_data()
            for i in range(start, end, 65536):
                chunk = DATA[i:min(end, i+65536)]
                if server.mode == "limited":
                    with LOCK:
                        server.next_time = max(server.next_time, time.monotonic()) + len(chunk)/(24*MIB)
                        delay = server.next_time - time.monotonic()
                    time.sleep(max(0, delay))
                elif server.mode == "paced":
                    time.sleep(.007)
                elif server.mode == "slow" and slow:
                    time.sleep(.012)
                self.wfile.write(chunk)
                with LOCK:
                    server.sent += len(chunk)
        except (BrokenPipeError, ConnectionResetError):
            pass


def rpc(root, op, **options):
    with socket.socket(socket.AF_UNIX) as client:
        client.settimeout(10)
        client.connect(str(root / "haul/daemon.sock"))
        client.sendall(json.dumps(dict(Version=1, Op=op, **options)).encode()+b"\n")
        response = json.loads(client.makefile().readline())
        if response.get("Error"):
            raise RuntimeError(response["Error"])
        return response


def wait_until(check, timeout=30):
    deadline = time.monotonic() + timeout
    while not check():
        if time.monotonic() > deadline:
            raise TimeoutError("benchmark stalled")
        time.sleep(.005)


def start(root, binary, settings):
    env = os.environ.copy()
    for key in ("XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR"):
        env[key] = str(root)
    (root/"haul").mkdir()
    (root/"haul/config.toml").write_text(
        f"[downloads]\ndirectory={json.dumps(str(root))}\n{settings}\n"
        "[ui]\nrefresh_interval='100ms'\n[desktop]\nnotifications=false\ntray=false\n")
    daemon = subprocess.Popen([binary, "daemon"], env=env, cwd=root)
    wait_until((root/"haul/daemon.sock").exists)
    return daemon, env


def run(root, env, origin, label, count, size, connections, tool, trial):
    origin.size, origin.requests, origin.sent, origin.next_time = size, 0, 0, 0
    paths = [root/f"{label}-{tool}-{trial}-{i}" for i in range(count)]
    urls = [f"http://127.0.0.1:{origin.server_port}/{p.name}" for p in paths]
    listing = root/"urls"
    listing.write_text("\n".join(urls)+"\n")
    wanted = hashlib.sha256(DATA[:size]).digest()
    begin = time.monotonic()
    if tool == "haul":
        rpc(root, "add", URLs=urls, MaxConnections=connections)
        wait_until(lambda: all(path.exists() for path in paths))
    else:
        args = ["--file", str(listing)] if count > 1 else urls
        subprocess.run([os.environ["HGET"], "-n", "8", *args], env=dict(env, HOME=str(root)), cwd=root,
                       stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, check=True, timeout=30)
    elapsed = time.monotonic()-begin
    for path in paths:
        with path.open("rb") as src:
            if hashlib.file_digest(src, "sha256").digest() != wanted:
                raise ValueError(f"wrong bytes for {label}")
        path.unlink()
    speed = size*count/MIB/elapsed
    print(json.dumps(dict(workload=label, tool=tool, trial=trial, mib_s=round(speed,2),
                          gets=origin.requests, extra=origin.sent-size*count)), flush=True)
    return speed


def matrix(binary):
    with tempfile.TemporaryDirectory() as tmp, Server(("127.0.0.1",0),Origin) as origin:
        threading.Thread(target=origin.serve_forever,daemon=True).start()
        root = Path(tmp)
        daemon,env = start(root,binary,"max_concurrent=2\nconnection_budget=8\nmin_split_size='1MiB'\nconnections_per_download=8")
        try:
            origin.mode = "paced"
            for mib in (.5, 4, 16, 64):
                for n in (1,4,8):
                    run(root,env,origin,f"candidate-{mib}-{n}",1,int(mib*MIB),n,"haul",0)
            for name,mode,count,size in [
                ("large","paced",1,128),("fast","fast",1,128),("batch","paced",6,4),
                ("latency","latency",1,32),("straggler","slow",1,32),("limited","limited",1,32)]:
                origin.mode=mode
                tools=["haul","hget"] if os.getenv("HGET") else ["haul"]
                speeds={tool:[] for tool in tools}
                for i in range(int(os.getenv("TRIALS",3))):
                    for tool in tools[::1 if i%2==0 else -1]:
                        speeds[tool].append(run(root,env,origin,name,count,size*MIB,8 if count==1 else 4,tool,i))
                summary={key:round(statistics.median(values),2) for key,values in speeds.items()}
                if "hget" in summary:
                    summary["ratio"]=round(summary["haul"]/summary["hget"],3)
                print(name,summary,flush=True)
        finally:
            daemon.terminate()
            daemon.wait(timeout=10)
            origin.shutdown()


if __name__ == "__main__":
    matrix(Path(sys.argv[1]).resolve())
