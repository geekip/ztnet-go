#!/usr/bin/env python3
"""Bundle notices from the installed runtime dependencies, without network access."""
import json
import shutil
import subprocess
import sys
from pathlib import Path

destination = Path(sys.argv[1]).resolve()
destination.mkdir(parents=True, exist_ok=True)
manifest = []


def copy_notices(name, version, directory):
    source = Path(directory)
    matches = sorted(
        path for path in source.iterdir()
        if path.is_file() and path.name.upper().startswith(
            ("LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS")
        )
    )
    if not matches:
        raise SystemExit(f"No license notice found for {name}; review before distribution")
    target = destination / name.replace("/", "_").replace("@", "")
    target.mkdir(parents=True, exist_ok=True)
    for path in matches:
        shutil.copyfile(path, target / path.name)
    manifest.append({"name": name, "version": version, "notices": [p.name for p in matches]})


go_root = subprocess.check_output(["go", "env", "GOROOT"], text=True).strip()
go_version = subprocess.check_output(["go", "version"], text=True).strip()
copy_notices("go-standard-library", go_version, go_root)

stream = subprocess.check_output(["go", "list", "-deps", "-json", "./cmd/ztnet"], text=True)
decoder = json.JSONDecoder()
modules = {}
while stream.strip():
    item, length = decoder.raw_decode(stream.lstrip())
    stream = stream.lstrip()[length:]
    module = item.get("Module")
    if module and not module.get("Main"):
        modules[module["Path"]] = module
for name, module in sorted(modules.items()):
    effective = module.get("Replace", module)
    copy_notices(name, effective.get("Version", "local"), effective["Dir"])

directories = subprocess.check_output(
    ["npm", "ls", "--prefix", "web", "--omit=dev", "--parseable", "--all"], text=True
).splitlines()
web_root = Path("web").resolve()
for directory in sorted(set(directories)):
    package_root = Path(directory).resolve()
    if package_root == web_root:
        continue
    info = json.loads((package_root / "package.json").read_text())
    copy_notices("npm-" + info["name"], info["version"], package_root)

(destination / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")
print(f"Collected notices for {len(manifest)} runtime components")
