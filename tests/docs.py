"""Check local guide links, anchors and release metadata without network access."""
from pathlib import Path
import re
import sys

root = Path(sys.argv[1] if len(sys.argv) > 1 else ".").resolve()
version = (root / "VERSION").read_text().strip()
assert re.fullmatch(r"(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)", version), version
assert f"## v{version}" in (root / "CHANGELOG.md").read_text().splitlines()
docs = [root / "README.md", root / "CHANGELOG.md", *(root / "docs").glob("*.md")]
for doc in docs:
    for link in re.findall(r"\]\(([^)]+)\)", doc.read_text()):
        if link.startswith(("https://", "http://")):
            continue
        dest, _, anchor = link.partition("#")
        target = (doc.parent / dest).resolve() if dest else doc
        assert target.is_relative_to(root) and target.is_file(), (doc, link)
        if anchor:
            titles = re.findall(r"^#+ (.+)$", target.read_text(), re.M)
            anchors = [re.sub(r"[^\w -]", "", t.lower()).replace(" ", "-") for t in titles]
            assert anchor in anchors, (doc, link)
print(f"v{version} documentation checked ({len(docs)} files)")
