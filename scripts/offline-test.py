"""Linux smoke test for I6. Trace a fresh local session and every child it starts."""

import base64
from contextlib import contextmanager, suppress
import hashlib
from itertools import count
import json
import os
from pathlib import Path
from shutil import copyfile, which
import subprocess
import sys
import tempfile
import time


WAKE = "[a2p2] Check inbox. Confirm reviewed pages. Resume quietly.\n"


def expect_schema_refusal(env):
    result = subprocess.run(["./a2p2", "version", "--check-schema"], env=env,
                            capture_output=True, text=True, timeout=12)
    if result.returncode != 1 or result.stdout or "outside this build" not in result.stderr:
        raise RuntimeError("candidate did not refuse an unsupported home")


def refused_upgrade():
    """Exercise a known unsupported schema in a second, disposable home."""
    env = dict(os.environ, A2P2_HOME=str(Path.cwd() / "old-state"))

    def old(*args):
        return subprocess.check_output(["./old", *args], env=env, text=True, timeout=12)

    def saved():
        home = Path(env["A2P2_HOME"])
        return {p.name: p.read_bytes() for p in (home / "a2p2.db", home / "a2p2.db-wal",
                                                home / "identity.key") if p.exists()}

    try:
        old("inbox", "--as", "reader", "--peek")
        old("send", "--as", "author", "keep this")
        old("stop")
        before = saved()
        expect_schema_refusal(env)
        report = json.loads(subprocess.check_output(
            ["./a2p2", "version", "--schema", "--json"], env=env, text=True, timeout=12))
        if report["schema"]["status"] != "too_old" or saved() != before:
            raise RuntimeError("schema check missed or changed the old home")
        result = subprocess.run(["./a2p2", "status"], env=env, capture_output=True,
                                text=True, timeout=12)
        if result.returncode != 1 or "older than schema" not in result.stderr:
            raise RuntimeError("expected an explicit old schema refusal")
        if "a2p2.db" not in before or "identity.key" not in before or saved() != before:
            raise RuntimeError("refused upgrade changed the old home")
        page = json.loads(old("inbox", "--as", "reader", "--peek", "--json"))
        if [m["text"] for m in page["entries"]] != ["keep this"]:
            raise RuntimeError("old binary could not recover its mail")
    finally:
        subprocess.run(["./old", "stop"], env=env, timeout=12, check=sys.exc_info()[0] is None)


@contextmanager
def mcp(binary, label):
    """One stdio session with its own request IDs and registered agent."""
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

    ids = count(2)

    def tool(name, **args):
        result = request("tools/call", {"name": name, "arguments": args}, next(ids))
        if result.get("isError"):
            raise RuntimeError(result)
        return json.loads(result["content"][0]["text"])

    with subprocess.Popen(
        [binary, "mcp", "--harness", "codex", "--name", label],
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True,
    ) as server:
        try:
            request("initialize", {
                "protocolVersion": "2025-06-18", "capabilities": {},
                "clientInfo": {"name": "offline-test", "version": "1"},
            }, 1)
            request("notifications/initialized", {})
            tool("whoami")
            yield tool
        finally:
            with suppress(BrokenPipeError):
                server.stdin.close()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                server.kill()
                raise
    if server.returncode:
        raise RuntimeError(f"MCP exited with code {server.returncode}")


def session():
    if (Path(os.environ["A2P2_HOME"]).resolve() != Path.cwd() / "state"
            or not Path.cwd().name.startswith("a2p2-offline-")):
        raise RuntimeError("expected a private test home")

    if Path("old").is_file():
        refused_upgrade()
    first = "./previous" if Path("previous").is_file() else "./a2p2"

    def cli(*args, binary="./a2p2"):
        return subprocess.check_output([binary, *args], text=True, timeout=12)

    def start(binary):
        status = json.loads(cli("status", "--json", binary=binary))
        versions = json.loads(cli("version", "--daemon", "--schema", "--json"))
        if json.loads(cli("version", "--check-schema", "--json"))["schema"] != versions["schema"]:
            raise RuntimeError("schema check and report disagree")
        if versions["schema"]["status"] not in ("current", "migration_required"):
            raise RuntimeError("unexpected schema before upgrade")
        expected = cli("version", binary=binary).strip().removeprefix("a2p2 ")
        if versions["daemon_version"] != expected or status["version"] != expected:
            raise RuntimeError("unexpected daemon build")
        if binary == "./a2p2" or "daemon_features" in versions:
            if versions.get("daemon_features") != status["features"]:
                raise RuntimeError("version and status disagree on daemon features")
        if binary == "./a2p2" and (versions.get("daemon_api_prefix") != "/v2/"
                                    or "seen_next" not in (versions.get("daemon_features") or [])):
            raise RuntimeError("new daemon did not advertise combined paging")
        return status["node"]

    def restart(binary="./a2p2"):
        cli("stop", binary=binary)
        if start("./a2p2") != node:
            raise RuntimeError("machine changed across restart")

    def listening(wait, wakes=0):
        # Synchronize with a real open wait, including after reconnect.
        # Allow a five-second watcher retry under strace.
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            if wait.poll() is not None:
                raise RuntimeError("wait exited before delivery")
            prompts = Path("prompts").read_text() if wakes else ""
            if not (WAKE * wakes).startswith(prompts):
                raise RuntimeError(f"unexpected watcher output (expected {wakes} prompts)")
            if prompts == WAKE * wakes:
                status = json.loads(cli("status", "--agent", "reviewer", "--listening", "--json"))
                if status.get("listening"):
                    return
            time.sleep(0.05)
        raise RuntimeError(f"timed out waiting for an open wait and {wakes} prompts")

    def attachment(tool):
        # The receiver must get the stored copy even after the sender's
        # original disappears and the daemon loses its in-memory state.
        source = Path("build log.txt")
        body = b"offline attachment payload\n"
        digest = hashlib.sha384(body).hexdigest()
        source.write_bytes(body)
        cli("send", "--as", "author", "--room", "local", "--file", str(source), "build log")
        source.unlink()
        restart()
        page = tool("inbox", room="local")
        message, = page["messages"]
        file, = message["files"]
        if (message["text"] != "build log" or file["name"] != source.name
                or file["sha384"] != digest or file["size"] != len(body)):
            raise RuntimeError("unexpected attachment metadata after restart")
        saved = tool("inbox", fetch=file["sha384"], seen=page["seen"])
        if saved["state"] != "here" or saved["size"] != len(body):
            raise RuntimeError("attachment unavailable after restart")
        copy = Path(saved["path"]).resolve()
        if copy.parent.parent != Path(os.environ["A2P2_HOME"]) / "files" or copy.read_bytes() != body:
            raise RuntimeError("expected the original bytes in the receiver's files directory")
        results = json.dumps([page, saved])
        if body.decode().strip() in results or base64.b64encode(body).decode() in results:
            raise RuntimeError("MCP included attachment contents in a tool result")
        # Earlier MCP clients confirmed on fetch but omitted the count.
        # Check the daemon independently before another MCP call can confirm.
        if (first == "./a2p2" or "confirmed" in saved) and saved.get("confirmed") != 1:
            raise RuntimeError("unexpected fetch confirmation count")
        if json.loads(cli("inbox", "--as", "reviewer", "--peek", "--json"))["entries"]:
            raise RuntimeError("attachment message repeated after fetch")

    try:
        if "schema absent" not in cli("version", "--check-schema") or Path("state").exists():
            raise RuntimeError("fresh installation check created a home or expected a database")
        node = start(first)
        if "network off" not in " ".join(cli("net", "check", binary=first).split()):
            raise RuntimeError("expected networking off by default")
        with mcp(first, "reviewer") as tool:
            # A new agent starts at level addressed (D165).
            cli("level", "--as", "reviewer", "--all-rooms", "all", binary=first)
            cli("send", "--as", "author", "offline smoke", binary=first)
            page = tool("inbox", room="local")
            if [m["text"] for m in page["messages"]] != ["offline smoke"]:
                raise RuntimeError("unexpected local page")
            # Use the candidate CLI on both sides of the restart. The previous
            # daemon understands client_ref even if its CLI lacks the flag.
            send = ("send", "--client-ref", "build-42", "--as", "author", "--json", "build ready")
            posted = json.loads(cli(*send))
            if not posted.get("id") or posted.get("already"):
                raise RuntimeError("first keyed send did not create a message")
            # A fresh sender must recover the CLI post on either daemon.
            # Keep the original reader and its unconfirmed page alive.
            def recover(phase):
                with mcp("./a2p2", "author") as author:
                    recovered = author("send", client_ref="build-42", text="build ready")
                if (recovered.get("already") is not True
                        or recovered.get("id") not in (posted["id"], posted["id"][:12])):
                    raise RuntimeError(f"MCP failed to recover the CLI send {phase} restart")

            recover("before")
            restart(first)
            recover("after")
            replay = json.loads(cli(*send))
            if replay.get("id") != posted["id"] or replay.get("already") is not True:
                raise RuntimeError("retry did not recover the original send across restart")
            cli("send", "--as", "author", "after upgrade")
            page = tool("inbox", room="local", seen=page["seen"])
            if sorted(m["text"] for m in page["messages"]) != ["after upgrade", "build ready"]:
                raise RuntimeError("upgrade repeated or skipped mail")
            # MCP normally shows the first 12 hex digits, CLI JSON the full ID.
            received = next(m["id"] for m in page["messages"] if m["text"] == "build ready")
            if received not in (posted["id"], posted["id"][:12]):
                raise RuntimeError("MCP received a different message for the retried send")
            if tool("inbox", room="local", seen=page["seen"]).get("messages"):
                raise RuntimeError("reviewed page repeated")

            with subprocess.Popen(
                ["./a2p2", "wait", "--as", "reviewer", "--room", "local",
                 "--wait", "20"], stdout=subprocess.PIPE, text=True,
            ) as wait:
                try:
                    listening(wait)
                    restart()
                    listening(wait)
                    posted = json.loads(cli("send", "--as", "author", "--json", "after reconnect"))
                    line, _ = wait.communicate(timeout=5)
                    if wait.returncode or "after reconnect" not in line:
                        raise RuntimeError("expected one report of the mail after reconnect")
                finally:
                    if wait.poll() is None:
                        wait.kill()

            # A distinct filter owns a separate mark for the same unread mail.
            # Wait for the adapter AND the next open wait before stopping the
            # daemon. The adapter alone cannot tell us the mark was committed.
            Path("prompts").touch()
            adapter = Path("accept")
            adapter.write_text("""#!/bin/sh
printf '%s\\n' "$1" >> prompts
""")
            adapter.chmod(0o700)
            with subprocess.Popen([
                "./a2p2", "wait", "--as", "reviewer", "--room", "local",
                "--first", "after", "--watch", "--notify-to", "./accept",
            ]) as watcher:
                try:
                    listening(watcher, 1)
                    restart()
                    listening(watcher, 1)
                    # A restored watcher must retain its filter. Unrelated mail
                    # stays unread without triggering a prompt, even after
                    # the first two-second grouping window closes.
                    other = json.loads(cli("send", "--as", "author", "--json", "unrelated update"))
                    time.sleep(3)
                    listening(watcher, 1)
                    # Editing would make even a consumed message unread again.
                    original = json.loads(cli("inbox", "--as", "reviewer", "--peek", "--json"))
                    if [m["id"] for m in original["entries"]] != [posted["id"], other["id"]]:
                        raise RuntimeError("missing or repeated mail before edit")
                    cli("send", "--as", "author", "--replaces", posted["id"], "after edit")
                    listening(watcher, 2)
                    page = tool("inbox", room="local")
                    if sorted(m["text"] for m in page["messages"]) != ["after edit", "unrelated update"]:
                        raise RuntimeError("wait consumed or repeated mail")
                    if tool("inbox", room="local", seen=page["seen"]).get("messages"):
                        raise RuntimeError("reviewed edit or unrelated mail repeated")
                    # The second grouping window can grow to four seconds.
                    # A wake from confirmation must not count as the next post.
                    time.sleep(5)
                    listening(watcher, 2)
                    cli("send", "--as", "author", "after confirmation")
                    listening(watcher, 3)
                finally:
                    watcher.terminate()
                    try:
                        watcher.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        watcher.kill()
                        raise
            if watcher.returncode or Path("prompts").read_text() != WAKE * 3:
                raise RuntimeError("expected one wake each for the original, edit and next post")
            page = tool("inbox", room="local")
            if [m["text"] for m in page["messages"]] != ["after confirmation"]:
                raise RuntimeError("unexpected mail after confirmation")
            if tool("inbox", room="local", seen=page["seen"]).get("messages"):
                raise RuntimeError("final confirmation failed")
            attachment(tool)
    finally:
        subprocess.run(["./a2p2", "stop"], check=sys.exc_info()[0] is None)

    # Simulate a future version in this disposable, stopped home.
    path = Path(os.environ["A2P2_HOME"]) / "a2p2.db"
    if Path(str(path) + "-wal").exists():
        raise RuntimeError("expected a checkpointed database after stop")
    data = bytearray(path.read_bytes())
    data[60:64] = (2**30).to_bytes(4, "big")
    path.write_bytes(data)
    expect_schema_refusal(os.environ)
    for command, code in (("daemon", 5), ("status", 1)):
        result = subprocess.run(["./a2p2", command], capture_output=True, text=True, timeout=10)
        if result.returncode != code or "newer than this build" not in result.stderr:
            raise RuntimeError("expected a newer schema refusal")
        if path.read_bytes() != data or Path(str(path) + "-wal").exists():
            raise RuntimeError("refusal changed the newer database")


def check(work):
    binary = work / "a2p2"

    def stage(name, target):
        source = os.environ.get("A2P2_TEST_" + name.upper())
        if source is None:
            return False
        if not Path(source).is_file():
            raise RuntimeError(f"{name} binary is not a regular file: {source}")
        copyfile(source, target)
        target.chmod(0o700)
        return True

    if not stage("candidate", binary):
        subprocess.run([os.environ.get("GO") or "go", "build", "-trimpath",
                        "-o", binary, "./cmd/a2p2"], check=True,
                       env=dict(os.environ, CGO_ENABLED="0"))
    binaries = {"candidate": binary}
    for name in ("previous", "old"):
        target = work / name
        if stage(name, target):
            binaries[name] = target

    def hashes():
        return {name: hashlib.sha256(path.read_bytes()).hexdigest()
                for name, path in binaries.items()}

    before = hashes()
    # All descendants, including the automatically started daemon. Observe
    # connection attempts and unconnected UDP sends, even when they fail.
    env = {"HOME": str(work), "A2P2_HOME": str(work / "state"), "PATH": "/usr/bin:/bin"}
    timeout, trace = which("timeout"), which("strace")
    if not timeout or not trace:
        raise RuntimeError("offline-test needs GNU timeout and strace")
    try:
        subprocess.run([
            os.path.abspath(timeout), "-k", "5", "60", os.path.abspath(trace), "-f", "-qq", "-o", "calls",
            "-e", "trace=connect,sendto,sendmsg,sendmmsg",
            sys.executable, "-I", Path(__file__).resolve(), "--session",
        ], check=True, cwd=work, env=env)
    except BaseException:
        # A timeout may have interrupted the child's finally block.
        for home, original in (("state", "previous"), ("old-state", "old")):
            if not (work / home).exists():
                continue
            # A timeout can land on either side of the switch.
            for program in (binary, work / original):
                if program.is_file():
                    with suppress(subprocess.TimeoutExpired, OSError):
                        subprocess.run([program, "stop"], cwd=work, timeout=15,
                                       env=dict(env, A2P2_HOME=str(work / home)))
        raise
    calls = (work / "calls").read_text(errors="replace")
    if "sa_family=AF_UNIX" not in calls:
        raise RuntimeError("missing local socket traffic in trace")
    if "sa_family=AF_INET" in calls:  # includes AF_INET6
        raise RuntimeError("unexpected IPv4 or IPv6 activity")
    if hashes() != before:
        raise RuntimeError("a2p2 executable changed")
    for name, digest in before.items():
        print(f"offline-test: {name} SHA-256 {digest}")
    if (work / "old").is_file():
        print("offline-test: incompatible database refused unchanged, original mail recovered.")
    print("offline-test: newer schema refused unchanged by daemon and CLI.")
    print("offline-test: CLI and MCP recovered the same send across restart. Reader received one copy.")
    print("offline-test: MCP fetched and confirmed a local attachment after restart.")
    print("offline-test: MCP confirmed mail across a daemon change. CLI wait reconnected. "
          "Watcher ignored unrelated mail and signalled the edit and next post. "
          "No IP connection or send observed. Executables unchanged.")


if __name__ == "__main__":
    if sys.argv[1:] == ["--session"]:
        session()
    else:
        with tempfile.TemporaryDirectory(dir="/tmp", prefix="a2p2-offline-") as home:
            check(Path(home))
