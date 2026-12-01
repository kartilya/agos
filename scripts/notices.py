#!/usr/bin/env python3
"""Write the licences of everything a release binary contains to one file.

Usage: scripts/notices.py BINARY OUT

The Go modules come from the binary's own build record, so the list can't
drift from what was linked. The interface's packages are web/package.json's
dependencies. A package with no licence file stops the release.
"""
import json
import pathlib
import subprocess
import sys

root = pathlib.Path(__file__).resolve().parent.parent
binary, out = sys.argv[1], pathlib.Path(sys.argv[2])


def go(*args):
    return subprocess.run(["go", *args], check=True, capture_output=True, text=True, cwd=root).stdout


# Licences that ask for no notice at all. A package under one of these may ship no licence file.
NO_NOTICE = {"Unlicense", "0BSD", "CC0-1.0"}


def licence(*folders):
    for folder in folders:
        for f in sorted(pathlib.Path(folder).iterdir()):
            if f.is_file() and f.name.lower().split(".")[0] in ("license", "licence", "copying", "unlicense"):
                return f.read_text(errors="replace").strip()
    sys.exit(f"notices: no licence file in {folders[0]}")


def npm_licence(pkg, declared):
    if declared in NO_NOTICE and not any(
        f.name.lower().split(".")[0] in ("license", "licence", "copying", "unlicense") for f in pkg.iterdir()
    ):
        return f"Its package declares the licence \"{declared}\" and ships no licence text. That licence asks for no notice."
    return licence(pkg)


def escaped(path):  # the module cache spells an upper-case letter as "!" and its lower case
    return "".join("!" + c.lower() if c.isupper() else c for c in path)


goroot = pathlib.Path(go("env", "GOROOT").strip())
# Homebrew keeps Go's licence one folder above GOROOT.
parts = [("Go (the standard library and runtime)", licence(goroot, goroot.parent))]
cache = pathlib.Path(go("env", "GOMODCACHE").strip())
for line in go("version", "-m", binary).splitlines():
    f = line.split()
    if f and f[0] == "dep":
        parts.append((f"{f[1]} {f[2]}", licence(cache / f"{escaped(f[1])}@{f[2]}")))
for name in sorted(json.loads((root / "web/package.json").read_text())["dependencies"]):
    pkg = root / "web/node_modules" / name
    meta = json.loads((pkg / "package.json").read_text())
    parts.append((f"{name} {meta['version']}", npm_licence(pkg, meta.get("license"))))
parts.append(("Mona Sans (the typeface)", (root / "web/public/fonts/MonaSans-OFL.txt").read_text().strip()))

rule = "=" * 78
text = "Agos includes the software below. Each part is used under its own licence.\n"
for title, body in parts:
    text += f"\n{rule}\n{title}\n{rule}\n\n{body}\n"
out.write_text(text)
print(f"notices: {len(parts)} parts -> {out}")
