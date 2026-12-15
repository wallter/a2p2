"""Linux smoke test for I6. Trace a fresh local session and every child it starts."""

from contextlib import suppress
import hashlib
import json
import os
from pathlib import Path
from shutil import which
import subprocess
import sys
import tempfile


def session():
    if (Path(os.environ["A2P2_HOME"]).resolve() != Path.cwd() / "state"
            or not Path.cwd().name.startswith("a2p2-offline-")):
        raise RuntimeError("expected a private test home")

    def cli(*args):
        return subprocess.check_output(["./a2p2", *args], text=True)

    def request(method, params, number=None):
        msg = {"jsonrpc": "2.0", "method": method, "params": params}
        if number is not None:
            msg["id"] = number
        server.stdin.write(json.dumps(msg) + "\n")
        server.stdin.flush()
        if number is None:
            return
        for line in server.stdout:
            response = json.loads(line)
            if response.get("id") == number:
                if "error" in response:
                    raise RuntimeError(response["error"])
                return response["result"]
        raise RuntimeError("MCP stopped before replying")

    def tool(number, name, **args):
        result = request("tools/call", {"name": name, "arguments": args}, number)
        if result.get("isError"):
            raise RuntimeError(result)
        return json.loads(result["content"][0]["text"])

    try:
        cli("version")
        cli("status")
        if "network off" not in " ".join(cli("net", "check").split()):
            raise RuntimeError("expected networking off by default")
        with subprocess.Popen(
            ["./a2p2", "mcp", "--harness", "codex", "--name", "reviewer"],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True,
        ) as server:
            request("initialize", {
                "protocolVersion": "2025-06-18", "capabilities": {},
                "clientInfo": {"name": "offline-test", "version": "1"},
            }, 1)
            request("notifications/initialized", {})
            tool(2, "whoami")
            cli("send", "--as", "author", "offline smoke")
            page = tool(3, "inbox", room="local")
            if [m["text"] for m in page["messages"]] != ["offline smoke"]:
                raise RuntimeError("unexpected local page")
            if tool(4, "inbox", room="local", seen=page["seen"]).get("messages"):
                raise RuntimeError("reviewed page repeated")
            server.stdin.close()
        if server.returncode:
            raise RuntimeError("MCP exited with code %d" % server.returncode)
    finally:
        subprocess.run(["./a2p2", "stop"], check=sys.exc_info()[0] is None)


def check(work):
    binary = work / "a2p2"
    subprocess.run([os.environ.get("GO") or "go", "build", "-trimpath",
                    "-o", binary, "./cmd/a2p2"], check=True,
                   env=dict(os.environ, CGO_ENABLED="0"))
    before = hashlib.sha256(binary.read_bytes()).digest()
    # All descendants, including the automatically started daemon. Observe
    # connection attempts and unconnected UDP sends, even when they fail.
    env = {"HOME": str(work), "A2P2_HOME": str(work / "state"), "PATH": "/usr/bin:/bin"}
    timeout, trace = which("timeout"), which("strace")
    if not timeout or not trace:
        raise RuntimeError("offline-test needs GNU timeout and strace")
    try:
        subprocess.run([
            os.path.abspath(timeout), "-k", "5", "45", os.path.abspath(trace), "-f", "-qq", "-o", "calls",
            "-e", "trace=connect,sendto,sendmsg,sendmmsg",
            sys.executable, "-I", Path(__file__).resolve(), "--session",
        ], check=True, cwd=work, env=env)
    except BaseException:
        # A timeout may have interrupted the child's finally block.
        with suppress(subprocess.TimeoutExpired, OSError):
            subprocess.run([binary, "stop"], cwd=work, env=env, timeout=15)
        raise
    calls = (work / "calls").read_text(errors="replace")
    if "sa_family=AF_UNIX" not in calls:
        raise RuntimeError("missing local socket traffic in trace")
    if "sa_family=AF_INET" in calls:  # includes AF_INET6
        raise RuntimeError("unexpected IPv4 or IPv6 activity")
    if hashlib.sha256(binary.read_bytes()).digest() != before:
        raise RuntimeError("a2p2 executable changed")
    print("offline-test: local CLI, daemon and MCP exchanged mail. "
          "No IP connection or send observed. Executable unchanged.")


if __name__ == "__main__":
    if sys.argv[1:] == ["--session"]:
        session()
    else:
        with tempfile.TemporaryDirectory(dir="/tmp", prefix="a2p2-offline-") as home:
            check(Path(home))
