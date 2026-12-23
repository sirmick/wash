#!/usr/bin/env python3
"""Provider-free ACP fixture: probe real attached CLI using agentd child env.

Runs against the named candidate during integrated acceptance. Configure this as an
isolated agent adapter command, never as an installed provider replacement.
No service credentials are minted or accepted through fixture configuration.
"""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import time


def probe(params):
    servers = params.get("mcpServers", [])
    matches = [s for s in servers if s.get("name") == "wash_source"]
    if len(matches) != 1:
        raise ValueError("live agentd did not inject exactly one wash_source bridge")
    server = matches[0]
    credentials = {e["name"]: e["value"] for e in server.get("env", [])}
    names = {"WASH_SOURCE_SOCKET", "WASH_SOURCE_TOKEN", "WASH_SOURCE_BINDING"}
    if set(credentials) != names or not all(credentials.values()):
        raise ValueError("unexpected attached child environment")
    if server.get("args") != ["serve", "--mcp", "--host", "wash"]:
        raise ValueError("unexpected injected Source bridge command")
    binary = Path(server["command"]).resolve(strict=True)
    runtime = Path(os.environ["WASH_RUNTIME_DIR"]).resolve(strict=True)
    output = Path(os.environ["M2_ACP_PROBE_DIR"]).resolve()
    output.relative_to(runtime)
    output.mkdir(parents=True, exist_ok=True, mode=0o700)
    env = {k: v for k, v in os.environ.items() if not k.startswith("WASH_SOURCE_")}
    env.update(credentials)
    argv = [str(binary), "status", "--host", "wash"]
    start = time.monotonic()
    completed = subprocess.run(argv, cwd=params["cwd"], env=env,
                               capture_output=True, timeout=25)
    def redact(data):
        return data.decode("utf-8", errors="backslashreplace").replace(
            credentials["WASH_SOURCE_TOKEN"], "[REDACTED]")
    stdout, stderr = redact(completed.stdout), redact(completed.stderr)
    evidence = {"argv": argv, "cwd": params["cwd"], "exit": completed.returncode,
                "seconds": time.monotonic() - start,
                "binary_sha256": hashlib.sha256(binary.read_bytes()).hexdigest(),
                "injected_server_names": [s.get("name") for s in servers],
                "credential_source": "ACP session mcpServers injected by live agentd",
                "stdout": stdout, "stderr": stderr}
    evidence_path = output / f"status-{os.getpid()}-{time.time_ns()}.json"
    with evidence_path.open("x") as f:
        os.chmod(evidence_path, 0o600)
        json.dump(evidence, f, indent=2)
        f.write("\n")
    if completed.returncode != 0:
        raise ValueError("attached status failed; see redacted runtime evidence")
    result = json.loads(completed.stdout)
    if result.get("root", {}).get("absolute_path") != params["cwd"]:
        raise ValueError("attached status returned wrong session root")


def main():
    session_id = f"m2-probe-{os.getpid()}"
    session_params = None
    for line in sys.stdin:
        request = json.loads(line)
        if "id" not in request:
            continue
        response = {"jsonrpc": "2.0", "id": request["id"]}
        method = request.get("method")
        try:
            if method == "initialize":
                result = {"protocolVersion": 1, "agentCapabilities": {"loadSession": True},
                          "agentInfo": {"name": "m2-attached-probe", "version": "1"}}
            elif method in ("session/new", "session/load"):
                session_params = request["params"]
                result = {"sessionId": session_id}
            elif method == "session/prompt":
                if session_params is None:
                    raise ValueError("no live session")
                probe(session_params)
                result = {"stopReason": "end_turn"}
            else:
                result = {}
            response["result"] = result
        except Exception:
            # Exceptions must not serialize injected MCP parameters or tokens.
            response["error"] = {"code": -32603, "message": "M2 attached probe failed; inspect private redacted evidence"}
        print(json.dumps(response), flush=True)


if __name__ == "__main__":
    main()
