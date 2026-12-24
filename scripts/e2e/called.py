"""called.py DIR TOOL: exit 0 when the agent run in DIR called the a2p2 tool.

DIR/mcp.log holds the JSON-RPC frames the harness sent to a2p2 mcp (see
logged.sh).
"""
import json
import os
import sys


def frames(path):
    if not os.path.exists(path):
        return
    with open(path, errors="replace") as f:
        for line in f:
            try:
                yield json.loads(line)
            except ValueError:
                continue


def main():
    d, tool = sys.argv[1], sys.argv[2]
    for m in frames(os.path.join(d, "mcp.log")):
        if not isinstance(m, dict) or m.get("method") != "tools/call":
            continue
        params = m.get("params") or {}
        if not isinstance(params, dict):
            continue
        if params.get("name") == tool:
            return 0
    return 1


sys.exit(main())
