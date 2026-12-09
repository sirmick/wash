#!/usr/bin/env python3
"""Summarise ACP wire captures (internal/acp/testdata/wire/<label>-<version>/).

    tools/acp-capture/summary.py internal/acp/testdata/wire/codex-openrouter-2.12.1

Per scenario: what the agent asked of wash (fs/*, terminal/*, permissions,
elicitation), the update kinds, every tool call's kind/title/rawInput/_meta,
usage, the stop reason, the reply text, and the harness's notes.
"""
import json
import sys
from collections import Counter
from pathlib import Path


def short(v, n=220):
    s = v if isinstance(v, str) else json.dumps(v, separators=(",", ":"))
    return s if len(s) <= n else s[:n] + "…"


def summarise(path):
    frames = [json.loads(l) for l in path.open()]
    calls, kinds, reply, usage, stops = Counter(), Counter(), [], [], []
    tools, perms, notes = [], [], []
    for f in frames:
        if f["dir"] == "note":
            notes.append(f"{f.get('kind')}: {short(f.get('text', ''), 400)}")
            continue
        fr = f.get("frame") or {}
        if not isinstance(fr, dict):
            continue
        m = fr.get("method")
        if f["dir"] == "in" and m:
            calls[m] += 1
            p = fr.get("params") or {}
            if m == "session/update":
                u = p.get("update") or {}
                k = u.get("sessionUpdate")
                kinds[k] += 1
                if k == "agent_message_chunk":
                    reply.append((u.get("content") or {}).get("text", ""))
                elif k == "usage_update":
                    usage.append({x: u[x] for x in u if x != "sessionUpdate"})
                elif k == "tool_call":
                    tools.append(f"{u.get('kind')} | {short(u.get('title'), 80)} | raw={short(u.get('rawInput'), 160)} | meta={short(u.get('_meta'), 160)}")
                elif k == "plan":
                    tools.append(f"PLAN {short(u.get('entries'), 300)}")
            elif m == "session/request_permission":
                tc = p.get("toolCall") or {}
                opts = [f"{o.get('optionId')}:{o.get('kind')}" for o in p.get("options", [])]
                perms.append(f"{tc.get('kind')} | {short(tc.get('title'), 80)} | raw={short(tc.get('rawInput'), 200)} | meta={short(tc.get('_meta'), 160)} | {opts}")
            elif m.startswith(("fs/", "terminal/")):
                if m == "terminal/create":
                    tools.append(f"TERMINAL {short(p.get('command'))} {short(p.get('args'))}")
        if f["dir"] == "in" and "result" in fr and isinstance(fr["result"], dict) and "stopReason" in fr["result"]:
            stops.append(fr["result"]["stopReason"])
        if f["dir"] == "in" and "error" in fr:
            notes.append(f"rpc error: {short(fr['error'], 300)}")
    print(f"## {path.stem}")
    print(f"  agent→wash: {dict(calls)}")
    print(f"  updates: {dict(kinds)}")
    for p in perms:
        print(f"  PERMISSION {p}")
    for t in tools:
        print(f"  {t}")
    if usage:
        print(f"  usage (last): {usage[-1]}")
    print(f"  stop: {stops}  reply: {short(''.join(reply), 160)!r}")
    for n in notes:
        print(f"  NOTE {n}")


for d in sys.argv[1:]:
    for p in sorted(Path(d).glob("*.jsonl")):
        summarise(p)
