#!/usr/bin/env python3
"""Create fresh private M2 fixtures; optionally exercise a real codeindex binary.

No browser/host contract assumptions. Refuses to reuse a run directory.
"""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import subprocess
import time


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("name")
    parser.add_argument("--binary", type=Path)
    args = parser.parse_args()
    if not args.name.replace("-", "").replace("_", "").isalnum():
        parser.error("name must contain only letters, digits, hyphens or underscores")
    runtime = Path(os.environ["WASH_RUNTIME_DIR"]).resolve()
    fixtures = Path(os.environ["WASH_FIXTURES"]).resolve()
    fixtures.relative_to(runtime)
    run = runtime / args.name
    run.mkdir(parents=True, exist_ok=False)
    source = fixtures / args.name
    source.mkdir(parents=True, exist_ok=False)
    commands = []

    def command(argv, cwd, expected=0):
        start = time.monotonic()
        p = subprocess.run([str(x) for x in argv], cwd=cwd, capture_output=True,
                           timeout=120, env={**os.environ, "GIT_CONFIG_NOSYSTEM": "1",
                                             "GIT_CONFIG_GLOBAL": "/dev/null"})
        stem = f"command-{len(commands):02d}"
        (run / (stem + ".stdout")).write_bytes(p.stdout)
        (run / (stem + ".stderr")).write_bytes(p.stderr)
        commands.append(dict(argv=[str(x) for x in argv], cwd=str(cwd),
                             exit=p.returncode, seconds=time.monotonic()-start, output=stem))
        (run / "commands.json").write_text(json.dumps(commands, indent=2) + "\n")
        if p.returncode != expected:
            raise RuntimeError(f"{stem}: expected exit {expected}, got {p.returncode}")
        return p

    files = {
        b"go.mod": b"module example.com/m2fixture\n\ngo 1.25.0\n",
        b"main.go": b'package main\n\n// M2Needle is a deterministic acceptance anchor.\nfunc M2Needle() string { return "M2Needle" }\n\nfunc main() { M2Needle() }\n',
        b"folder with spaces/notes.txt": "M2Needle text\nUnicode: café\n".encode(),
        b"colon:name.txt": b"M2Needle colon\n",
        b"line\nbreak.txt": b"M2Needle newline\n",
        b"raw-\xff.txt": b"M2Needle raw path\n",
        b"pixel.png": base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aN1sAAAAASUVORK5CYII="),
    }
    inventory = []
    for name, data in files.items():
        path = os.fsencode(source) + b"/" + name
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "xb") as f:
            f.write(data)
        inventory.append(dict(path_base64=base64.b64encode(name).decode(),
                              sha256=hashlib.sha256(data).hexdigest(), bytes=len(data)))
    command(["git", "init", "-q", "--initial-branch=fixture"], source)
    command(["git", "add", "--all"], source)
    command(["git", "-c", "user.name=M2 QA", "-c", "user.email=m2@example.invalid",
             "-c", "commit.gpgsign=false", "commit", "-qm", "M2 deterministic contents"], source)
    sibling = fixtures / (args.name + "-worktree")
    command(["git", "worktree", "add", "--detach", str(sibling)], source)
    (sibling / "main.go").write_text('package main\nfunc WorktreeOnly() {}\nfunc main() {}\n')
    manifest = dict(source=str(source), worktree=str(sibling), files=inventory,
                    symbol_line=4, symbol_column=1, port_base=int(os.environ["WASH_PORT_BASE"]),
                    note="File bytes deterministic; Git commit timestamps are not pinned. No M2 integration pass implied.")
    if args.binary:
        binary = args.binary.resolve(strict=True)
        manifest["binary"] = dict(path=str(binary), sha256=hashlib.sha256(binary.read_bytes()).hexdigest())
        index = run / "index.sqlite"
        def cli(op, *extra):
            return command([binary, op, "--root", source, "--index", index, *extra], run)
        cli("scan")
        cli("status")
        hits = json.loads(cli("search", "M2Needle").stdout)["hits"]
        if not hits:
            raise RuntimeError("real engine returned empty fixture search")
        cli("inspect", hits[0]["id"])
        manifest["real_engine_smoke"] = "scan/status/nonempty search/inspect passed"
    (run / "fixture.json").write_text(json.dumps(manifest, indent=2) + "\n")
    print(run / "fixture.json")


if __name__ == "__main__":
    main()
