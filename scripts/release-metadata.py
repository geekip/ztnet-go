#!/usr/bin/env python3
"""Determine whether this trusted workflow event requests a new release."""
import json
import os
import re
import subprocess
from pathlib import Path

version = Path("VERSION").read_text().strip()
if not re.fullmatch(r"v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?", version):
    raise SystemExit("Invalid VERSION")

event_name = os.environ.get("GITHUB_EVENT_NAME", "")
ref = os.environ.get("GITHUB_REF", "")
event_file = os.environ.get("GITHUB_EVENT_PATH")
event = json.loads(Path(event_file).read_text()) if event_file else {}
publish = False

if event_name == "push" and ref.startswith("refs/tags/v"):
    if ref.removeprefix("refs/tags/") != version:
        raise SystemExit("Tag must match VERSION exactly")
    publish = True
elif event_name == "push" and ref == "refs/heads/main":
    before = event.get("before", "")
    if before and set(before) != {"0"}:
        changes = subprocess.check_output(
            ["git", "diff", "--name-only", before, os.environ["GITHUB_SHA"]], text=True
        ).splitlines()
        publish = "VERSION" in changes
    else:
        publish = True
elif event_name == "workflow_dispatch" and ref == "refs/heads/main":
    publish = str(event.get("inputs", {}).get("publish", "false")).lower() == "true"

output = f"version={version}\npublish={str(publish).lower()}\n"
if os.environ.get("GITHUB_OUTPUT"):
    with open(os.environ["GITHUB_OUTPUT"], "a") as out:
        out.write(output)
print(output, end="")
