"""Linux process measurements on a private socket, pty and D-Bus session."""
import fcntl
import hashlib
import json
import os
from pathlib import Path
import pty
import socket
import struct
import subprocess
import sys
import tempfile
import termios
import threading
import time

from workloads import DATA, MIB, Origin, Server, rpc, start, wait_until


def sample(pid):
    base = Path(f"/proc/{pid}")
    fields = (base/"stat").read_text().split()
    io = dict(line.split(": ") for line in (base/"io").read_text().splitlines())
    return dict(rss_mib=round(int(fields[23])*os.sysconf("SC_PAGE_SIZE")/MIB,2),
                cpu_s=(int(fields[13])+int(fields[14]))/os.sysconf("SC_CLK_TCK"),
                fds=len(list((base/"fd").iterdir())), disk_read=int(io["read_bytes"]),
                disk_write=int(io["write_bytes"]))


def report(root, label, procs):
    values = {k: sample(pid) for k, pid in procs.items()}
    print(json.dumps(dict(phase=label, processes=values,
                          goroutines=rpc(root,"metrics")["Goroutines"])), flush=True)
    return values


def terminal(binary,env):
    master, slave = pty.openpty()
    fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",34,120,0,0))
    def attach():
        os.setsid()
        fcntl.ioctl(0,termios.TIOCSCTTY,0)
    proc = subprocess.Popen([binary],env=dict(env,TERM="xterm-256color"),stdin=slave,
                            stdout=slave,stderr=slave,preexec_fn=attach)
    os.close(slave)
    def drain():
        try:
            while os.read(master,65536):
                pass
        except OSError:
            pass
        finally:
            os.close(master)
    threading.Thread(target=drain,daemon=True).start()
    return proc


def tray(binary, env):
    if not os.getenv("HAUL_PRIVATE_BUS"):
        return None
    import dbus
    import dbus.service
    from dbus.mainloop.glib import DBusGMainLoop
    from gi.repository import GLib
    DBusGMainLoop(set_as_default=True)
    bus = dbus.SessionBus()
    class Watcher(dbus.service.Object):
        @dbus.service.method("org.kde.StatusNotifierWatcher",in_signature="s")
        def RegisterStatusNotifierItem(self, service):
            self.service = service
    if os.getenv("HAUL_GNOME"):
        wait_until(lambda:bus.name_has_owner("org.kde.StatusNotifierWatcher"))
        watcher = None
    else:
        watcher = Watcher(dbus.service.BusName("org.kde.StatusNotifierWatcher",bus),
                          "/StatusNotifierWatcher")
    threading.Thread(target=GLib.MainLoop().run, daemon=True).start()
    proc = subprocess.Popen([binary,"tray"],env=env)
    proc.watcher = watcher
    wait_until(lambda:bus.name_has_owner(f"org.kde.StatusNotifierItem-{proc.pid}-1"))
    if watcher is None:
        owner = bus.get_name_owner("org.kde.StatusNotifierWatcher")
        assert owner == bus.get_name_owner("org.gnome.Shell")
        print("GNOME Shell owns the AppIndicator watcher")
    menu = bus.get_object(f"org.kde.StatusNotifierItem-{proc.pid}-1",
                          "/StatusNotifierItem/menu", introspect=False)
    def check_icon():
        item = bus.get_object(f"org.kde.StatusNotifierItem-{proc.pid}-1",
                              "/StatusNotifierItem", introspect=False)
        properties = dbus.Interface(item, "org.freedesktop.DBus.Properties")
        pixmaps = properties.Get("org.kde.StatusNotifierItem", "IconPixmap",
                                 byte_arrays=True, timeout=2)
        # Check ARGB pixels served to the panel, including the transparent arrow and margins.
        for width, height, pixels in pixmaps:
            if (width, height) == (64, 64) and len(pixels) == 64 * 64 * 4:
                assert pixels[0] == 0 and pixels[::4].count(255) > 1000
                assert pixels.count(bytes.fromhex("ffecedef")) > 50
                assert all(pixels[4*(64*y+32)] == 0 for y in (2, 18, 28, 54))
                print("Transparent Haul tray icon present (64x64 ARGB)")
                return
        raise AssertionError("Missing Haul tray icon")
    proc.check_icon = check_icon
    def menu_contains(label):
        interface = dbus.Interface(menu, "com.canonical.dbusmenu")
        interface.AboutToShow(0, timeout=2)
        _, layout = interface.GetLayout(
            0, -1, dbus.Array([], signature="s"), timeout=2)
        return label in str(layout) and "Open Haul" in str(layout)
    proc.menu_contains = menu_contains
    return proc


def measure(binary,root,server):
    begin = time.monotonic()
    daemon,env = start(root,binary,"")
    procs = {"daemon":daemon.pid}
    children = [daemon]
    try:
        rpc(root,"status")
        cold = time.monotonic()-begin
        begin = time.monotonic()
        for _ in range(20):
            rpc(root,"status")
        print(json.dumps(dict(cold_ms=round(cold*1000,2),warm_rpc_ms=round((time.monotonic()-begin)*50,3))))
        idle = sample(daemon.pid)
        time.sleep(3)
        current = report(root,"idle",procs)["daemon"]
        cpu = (current["cpu_s"]-idle["cpu_s"])*100/3
        print(json.dumps(dict(idle_percent=round(cpu,3))))
        server.mode,server.size,server.requests,server.sent="paced",128*MIB,0,0
        job = rpc(root,"add",MaxConnections=2,URLs=[f"http://127.0.0.1:{server.server_port}/large"])["IDs"][0]
        def state():
            return rpc(root,"list")["Queue"]["Jobs"][0]
        wait_until(lambda: state()["Done"]>0)
        procs["engine"] = int(subprocess.check_output(["pgrep","-P",str(daemon.pid),"aria2c"]).strip())
        active=report(root,"active",procs)
        if sum(p["rss_mib"] for p in active.values())>30:
            print("::warning::Active headless RSS exceeds 30 MiB")
        for name,spawn in [("tui",terminal),("tray",tray)]:
            proc=spawn(binary,env)
            if proc is not None:
                children.append(proc)
                time.sleep(.3)
                if proc.poll() is not None:
                    raise RuntimeError(name+" exited")
                procs[name]=proc.pid
                values=report(root,"with_"+name,procs)
                if name=="tui" and sum(p["rss_mib"] for p in values.values())>45:
                    print("::warning::RSS with TUI exceeds 45 MiB")
        if "tray" in procs:
            proc.check_icon()
            wait_until(lambda:proc.menu_contains("1 active"))
            wait_until(lambda:bool(state().get("Rates")))
            print("Tray active and aria2 server rates available")
        for i in range(int(os.getenv("CYCLES",12))):
            rpc(root,"pause",IDs=[job])
            wait_until(lambda:state()["State"]=="paused")
            if not i and "tray" in procs:
                wait_until(lambda:proc.menu_contains("1 paused"))
                print("Tray paused")
            with socket.socket(socket.AF_UNIX) as stream:
                stream.connect(str(root/"haul/daemon.sock"))
                stream.sendall(b'{"Version":1,"Op":"watch"}\n')
                assert stream.recv(1024)
            rpc(root,"resume",IDs=[job])
            wait_until(lambda:state()["State"]=="downloading" and not state().get("Phase"))
            if i==0:
                report(root,"reconnected",procs)
        wait_until(lambda:state()["State"]=="completed",60)
        with (root/"large").open("rb") as f:
            assert hashlib.file_digest(f,"sha256").digest()==hashlib.sha256(DATA[:128*MIB]).digest()
        results=report(root,"settled",procs)
        if cpu>1 or results["daemon"]["fds"]>idle["fds"]+20:
            print("::warning::Idle CPU or descriptor growth exceeded benchmark goals")
    finally:
        for proc in reversed(children):
            proc.terminate()
            try:
                proc.wait(timeout=8)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


if __name__=="__main__":
    with tempfile.TemporaryDirectory() as tmp, Server(("127.0.0.1",0),Origin) as origin:
        threading.Thread(target=origin.serve_forever,daemon=True).start()
        try:
            measure(Path(sys.argv[1]).resolve(), Path(tmp), origin)
        finally:
            origin.shutdown()
