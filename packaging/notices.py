"""Collect the license texts shipped by the Go runtime and linked modules."""
from pathlib import Path
import os
import subprocess


def go(*args):
    return subprocess.check_output(["go", *args], text=True,
                                   env=dict(os.environ, CGO_ENABLED="0", GOOS="linux"))


def include(label, file):
    print(f"\n=== {label} / {file.name} ===\n")
    print("\n".join(line.rstrip() for line in file.read_text().strip().splitlines()))


print("Third-party notices for Haul Linux binaries")
include("Go", Path(go("env", "GOROOT").strip()) / "LICENSE")
fmt = "{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}}\t{{.Dir}}{{end}}{{end}}"
modules = go("list", "-mod=readonly", "-deps", "-f", fmt, "./cmd/haul")
for record in sorted(set(modules.splitlines()) - {""}):
    name, directory = record.split("\t", 1)
    files = sorted(p for p in Path(directory).iterdir() if p.is_file()
                   and p.name.upper().startswith(("LICENSE", "COPYING", "NOTICE")))
    if not files:
        raise SystemExit(f"Check license for {name}")
    for file in files:
        include(name, file)
