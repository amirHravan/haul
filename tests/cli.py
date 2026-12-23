"""Exercise the built CLI against a temporary daemon and loopback origin."""
import http.server
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import threading
import time


def check(binary, root):
    env = os.environ.copy()
    for key in ("XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR"):
        env[key] = str(root)
    (root / "haul").mkdir()
    (root / "haul/config.toml").write_text(
        f'[downloads]\ndirectory="{root}/out"\n[desktop]\ntray=false\nnotifications=false\n')
    data = b"abcdefgh"

    class Origin(http.server.BaseHTTPRequestHandler):
        def do_HEAD(self):
            if self.path.startswith("/missing"):
                self.send_error(404)
                return
            body = data if self.path.startswith("/tiny") else (root / "tone.mp3").read_bytes()
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.send_header("Content-Type", "audio/mpeg")
            self.end_headers()
            if self.command == "GET":
                self.wfile.write(body)

        do_GET = do_HEAD

        def log_message(self, *_):
            pass

    def cli(*args, code=0):
        r = subprocess.run([binary, *args, "--json"], env=env, timeout=30,
                           capture_output=True, text=True)
        assert r.returncode == code, (r.returncode, r.stderr)
        assert "secret" not in r.stdout + r.stderr
        return json.loads(r.stdout)

    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Origin) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        url = f"http://127.0.0.1:{server.server_port}"
        daemon = subprocess.Popen([binary, "daemon"], env=env)
        try:
            for _ in range(100):
                if (root / "haul/daemon.sock").exists():
                    break
                time.sleep(.05)
            else:
                raise RuntimeError("isolated daemon did not start")
            job = cli(url+"/tiny?secret", "--wait")["Jobs"][0]
            assert job["State"] == "completed" and (root/"out/tiny").read_bytes() == data
            assert cli("pause", job["ID"], code=1)["Results"][0]["Status"] == "skipped"
            assert cli(url+"/missing", "--wait", code=2)["Jobs"][0]["State"] == "failed"
            assert len(cli("status")["Jobs"]) == 2
            if all(shutil.which(tool) for tool in ("yt-dlp", "ffmpeg", "ffprobe")):
                tone = root / "tone.mp3"
                subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi", "-i",
                                "sine=duration=1", tone], check=True)
                result = cli("add", url+"/tone.mp3", "--audio", "--engine", "yt-dlp", "--wait")
                assert result["Jobs"][0]["State"] == "completed"
                assert (root/"out/tone.mp3").read_bytes() == tone.read_bytes()
        finally:
            daemon.terminate()
            daemon.wait(timeout=10)
            server.shutdown()


with tempfile.TemporaryDirectory() as tmp:
    check(str(Path(sys.argv[1]).resolve()), Path(tmp))
