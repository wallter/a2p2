# Shared by the local and hosted runners. Both set root and bin.
# logged DIR: a wrapper around a2p2 that appends the MCP frames it is sent
# to DIR/mcp.log. The log path is written into the wrapper, since Hermes
# passes a server only a few environment variables.
logged() {
  printf '#!/bin/sh\ntee -a "%s/mcp.log" | "%s" "$@"\n' "$1" "$bin" > "$1/a2p2-logged"
  chmod +x "$1/a2p2-logged"
  echo "$1/a2p2-logged"
}

# called DIR TOOL: whether the agent in DIR called that a2p2 tool.
called() { python3 "$root/scripts/e2e/called.py" "$1" "$2"; }
