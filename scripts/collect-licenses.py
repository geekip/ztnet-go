#!/usr/bin/env python3
"""Bundle notices from the installed runtime dependencies, without network access."""
import json
import hashlib
import re
import shutil
import subprocess
import sys
from pathlib import Path

destination = Path(sys.argv[1]).resolve()
destination.mkdir(parents=True, exist_ok=True)
manifest = []


def copy_notices(name, version, directory, npm_package=None):
    source = Path(directory)
    matches = sorted(
        path for path in source.iterdir()
        if path.is_file() and path.name.upper().startswith(
            ("LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS")
        )
    )
    override = None
    if npm_package and not any(
        p.name.upper().startswith(("LICENSE", "LICENCE", "COPYING")) for p in matches
    ):
        override_root = Path(__file__).resolve().parent.parent / "licenses" / "npm-overrides"
        override_directory = override_root / npm_package.replace("/", "_").replace("@", "")
        metadata_path = override_directory / "SOURCE.json"
        if metadata_path.is_file():
            override = json.loads(metadata_path.read_text())
            if override.get("package") != npm_package or override.get("version") != version:
                raise SystemExit(
                    f"License override version mismatch for {npm_package}@{version}; "
                    "review the exact upstream release before distribution"
                )
            commit = override.get("commit", "")
            if not re.fullmatch(r"[0-9a-f]{40}", commit) or commit not in override.get("source_url", ""):
                raise SystemExit(f"License override must pin a source commit for {npm_package}")
            license_path = override_directory / "LICENSE"
            if not license_path.is_file() or hashlib.sha256(license_path.read_bytes()).hexdigest() != override.get("license_sha256"):
                raise SystemExit(f"License override is missing or its digest changed for {npm_package}")
            matches.extend([license_path, metadata_path])
    if not matches or not any(
        p.name.upper().startswith(("LICENSE", "LICENCE", "COPYING")) for p in matches
    ):
        raise SystemExit(f"No license notice found for {name}; review before distribution")
    target = destination / name.replace("/", "_").replace("@", "")
    target.mkdir(parents=True, exist_ok=True)
    for path in matches:
        shutil.copyfile(path, target / path.name)
    entry = {"name": name, "version": version, "notices": [p.name for p in matches]}
    if override:
        entry["license_source"] = override
    manifest.append(entry)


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
    copy_notices("npm-" + info["name"], info["version"], package_root, npm_package=info["name"])

# These build-time packages contribute CSS shipped inside the binary.
for name in ("tailwindcss", "daisyui"):
    package_root = web_root / "node_modules" / name
    info = json.loads((package_root / "package.json").read_text())
    copy_notices("npm-" + name, info["version"], package_root, npm_package=name)

embedded = [
    ("ztnet-upstream-ui", "ecca2cabed92aa6ef964561c03df7808ab4ec82a", [Path("web/UPSTREAM-LICENSE")]),
    ("ejs-embedded", "5.0.1", [Path("internal/compat/assets/EJS-LICENSE")]),
    ("zerotier-flow-rule-compiler", "ZTNET-ecca2cab", [Path("licenses/flow-compiler/NOTICE"), Path("licenses/flow-compiler/LICENSE")]),
]
for name, version, notices in embedded:
    target = destination / name
    target.mkdir(parents=True, exist_ok=True)
    for source in notices:
        shutil.copyfile(source, target / source.name)
    manifest.append({"name": name, "version": version, "notices": [p.name for p in notices]})

(destination / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")
print(f"Collected notices for {len(manifest)} runtime components")
