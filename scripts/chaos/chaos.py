#!/usr/bin/env python3
"""Chaos run of real a2p2 daemons in Docker containers (requirements D1 to
D6, D9, N1). Python 3 standard library only.

    chaos.py run   [--topology mesh|hub] [--nodes 3|6] [--duration 90] [--seed 1]
                   [--settle 420] [--budget SECONDS] [--out DIR] [--sabotage isolate] [--keep]
    chaos.py check DIR [--drop NODE:AUTHOR] [--corrupt] [--unverify KIND] [--empty]
                       [--add-field NAME] [--flip-local] [--leak]

--topology hub runs one listening hub and laptops that only dial out and
cannot reach each other, through scripted episodes from the seed (see
run_hub and docs/TESTING.md, "The hub run"); the text below describes the
mesh run, whose workload and checks the hub run shares.

`run` builds the static Linux binary into an image tagged for this run,
starts one daemon per container (its own home volume, one user-defined
network, the last node outbound only), forms one room by real invites and
confirmations answered at a pseudo-terminal inside the containers, runs a
workload on every node while a fault schedule made from the seed runs
(kill -9 and restart, pause, network disconnect, a partition into two
halves with a kill inside it), heals everything, waits for the room to
settle, and checks what every member holds and was shown.

Every Docker object a run makes carries a name with a random run id and
the label a2p2chaos.run=<run id>; a name already in use fails the run
instead of being reused. Cleanup removes only the objects Docker returned
to this run and those carrying its label, also on SIGINT and SIGTERM, and
says what it could not remove. --keep leaves them and prints them.

Exit status: 0 every check passed; 1 a check failed (a violation); 2 the
run could not be carried out, was interrupted, or its cleanup failed; 3
inconclusive (a fault, a member's inbox or a behaviour the checks rely on
was not shown to have happened).

`check DIR` evaluates the snapshot a run left in DIR again. To show that
it fails when it should: --drop NODE:AUTHOR deletes AUTHOR's records from
NODE's copy; --corrupt changes one message's text the same way on every
member; --unverify KIND marks every fault of that kind as not applied;
--empty removes every send, read and record (a run in which nothing got
through); --add-field NAME gives one entry a field the checker does not
know; --flip-local makes one entry's from_this_machine wrong; --leak (hub
runs) puts a message sent after the removal into the removed laptop's copy.
"""

import argparse
import collections
import datetime
import json
import os
import random
import re
import secrets
import shlex
import shutil
import signal
import subprocess
import sys
import threading
import time

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
HERE = os.path.dirname(os.path.abspath(__file__))
PREFIX = "a2p2chaos"
LABEL = "a2p2chaos.run"
ROOM = "chaos"
AGENT = "w"
TEXT_RE = re.compile(r"^([maorsfdx]) (n\d+) (\d+)(?: (.*))?$")
FAULTS = ("kill", "start", "pause", "unpause", "disconnect", "connect", "partition", "heal")
SCRUB_WAIT = 75  # seconds: the daemon scrubs its store every minute (DECISIONS D43)
T0 = time.monotonic()

# --------------------------------------------------------------------------
# Small helpers


def now():
    """Seconds since the driver started; every recorded time uses it."""
    return time.monotonic() - T0


class Log:
    """Timestamped lines to the run's log file and to stderr."""

    def __init__(self, path):
        self.f = open(path, "a", buffering=1)
        self.mu = threading.Lock()

    def __call__(self, *parts):
        line = "%7.1fs %s" % (now(), " ".join(str(p) for p in parts))
        with self.mu:
            self.f.write(line + "\n")
            print(line, file=sys.stderr, flush=True)


def sh(args, timeout=120, check=False, input=None):
    """Run a host command; returns (rc, stdout, stderr)."""
    try:
        p = subprocess.run(args, capture_output=True, text=True, timeout=timeout, input=input)
    except subprocess.TimeoutExpired:
        return 124, "", "timeout after %ss" % timeout
    if check and p.returncode != 0:
        raise RuntimeError("%s: %s" % (" ".join(args), p.stderr.strip() or p.stdout.strip()))
    return p.returncode, p.stdout, p.stderr


def last_json(out):
    """The last line of out that is a JSON object (pty output mixes prompts in)."""
    for line in reversed(out.replace("\r", "").splitlines()):
        line = line.strip()
        i = line.find("{")
        if i >= 0:
            try:
                return json.loads(line[i:])
            except ValueError:
                continue
    return None


def iso_seconds(s):
    """An ISO time such as 2026-11-24T15:01:27.635Z as Unix seconds."""
    return datetime.datetime.strptime(s, "%Y-%m-%dT%H:%M:%S.%fZ").replace(
        tzinfo=datetime.timezone.utc).timestamp()


class Interrupted(Exception):
    pass


def parallel(fn, items):
    """fn(item) for every item at the same time; re-raises the first error."""
    errors = []

    def one(x):
        try:
            fn(x)
        except Exception as e:  # noqa: BLE001 - reported to the caller
            errors.append(e)

    threads = [threading.Thread(target=one, args=(x,), daemon=True) for x in items]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    if errors:
        raise errors[0]


# --------------------------------------------------------------------------
# What this run owns in Docker


class Owned:
    """The Docker objects this run created, by the ids Docker returned
    (volumes by name, which is their id), and their removal."""

    def __init__(self, run_id, log):
        self.run_id, self.log = run_id, log
        self.label = "%s=%s" % (LABEL, run_id)
        self.containers, self.volumes, self.networks, self.images = [], [], [], []
        self.inflight = 0  # volume and container creations still running (threads)
        self.mu = threading.Lock()

    def creating(self, delta):
        with self.mu:
            self.inflight += delta

    def name(self, what):
        return "%s-%s-%s" % (PREFIX, self.run_id, what)

    def _absent(self, kind, name):
        rc, _, _ = sh(["docker", kind, "inspect", name])
        if rc == 0:
            raise RuntimeError("a %s named %s already exists; this run does not reuse it" % (kind, name))

    def image(self, ctx):
        tag = "%s:%s" % (PREFIX, self.run_id)
        self._absent("image", tag)
        rc, out, err = sh(["docker", "build", "-q", "--label", self.label, "-t", tag, ctx], timeout=600)
        if rc != 0:
            raise RuntimeError("docker build: " + err.strip())
        self.images.append(out.strip())
        return tag

    def network(self, subnet):
        name = self.name("net")
        self._absent("network", name)
        rc, out, err = sh(["docker", "network", "create", "--label", self.label, "--subnet", subnet, name])
        if rc != 0:
            return None, err
        self.networks.append(out.strip())
        return name, ""

    def volume(self, what):
        name = self.name(what)
        self._absent("volume", name)
        sh(["docker", "volume", "create", "--label", self.label, name], check=True)
        rc, out, _ = sh(["docker", "volume", "inspect", "-f", '{{index .Labels "%s"}}' % LABEL, name])
        if out.strip() != self.run_id:
            raise RuntimeError("volume %s does not carry this run's label; leaving it alone" % name)
        self.volumes.append(name)
        return name

    def container(self, args):
        rc, out, err = sh(["docker", "run", "-d", "--label", self.label] + args)
        if rc != 0:
            raise RuntimeError("docker run: " + err.strip())
        self.containers.append(out.strip())
        return out.strip()

    def describe(self):
        return {"label": self.label, "containers": self.containers, "volumes": self.volumes,
                "networks": self.networks, "images": self.images}

    def remove(self):
        """Removes what this run owns; returns the failures, as sentences."""
        failures = []
        # A creation still running in a thread (the run was stopped during
        # setup) would make an object after the sweep: wait for it first.
        deadline = time.monotonic() + 20
        while self.inflight and time.monotonic() < deadline:
            time.sleep(0.5)

        def rm(args, what):
            rc, _, err = sh(args, timeout=120)
            if rc != 0 and "No such" not in err and "not found" not in err:
                failures.append("could not remove %s: %s" % (what, err.strip()[:200]))

        # By the label as well: a container docker run made before failing.
        listed = {}
        for kind, cmd in (("container", ["docker", "ps", "-aq", "--no-trunc"]),
                          ("volume", ["docker", "volume", "ls", "-q"]),
                          ("network", ["docker", "network", "ls", "-q", "--no-trunc"])):
            rc, out, _ = sh(cmd + ["--filter", "label=" + self.label])
            listed[kind] = out.split() if rc == 0 else []
        for c in dict.fromkeys(self.containers + listed["container"]):
            rm(["docker", "rm", "-f", c], "container " + c[:12])
        for v in dict.fromkeys(self.volumes + listed["volume"]):
            rm(["docker", "volume", "rm", v], "volume " + v)
        for n in dict.fromkeys(self.networks + listed["network"]):
            rm(["docker", "network", "rm", n], "network " + n[:12])
        for i in self.images:
            rm(["docker", "image", "rm", i], "image " + i[:19])
        rc, out, _ = sh(["docker", "images", "-q", "--filter", "label=" + self.label])
        for i in out.split():
            rm(["docker", "image", "rm", "-f", i], "image " + i)
        # What is left with the label is a failure even if every command passed.
        for kind, cmd in (("container", ["docker", "ps", "-aq"]), ("volume", ["docker", "volume", "ls", "-q"]),
                          ("network", ["docker", "network", "ls", "-q"]), ("image", ["docker", "images", "-q"])):
            rc, out, _ = sh(cmd + ["--filter", "label=" + self.label])
            if out.split():
                failures.append("%s(s) with label %s are still there: %s" % (kind, self.label, " ".join(out.split())))
        return failures


# --------------------------------------------------------------------------
# The cluster: containers, network, faults


class Cluster:
    def __init__(self, owned, image, n, out, log, topology="mesh"):
        self.owned, self.image, self.n, self.out, self.log = owned, image, n, out, log
        self.topology = topology
        self.names = ["n%d" % (i + 1) for i in range(n)]
        self.net = None
        self.subnet = None
        self.ip = {}
        self.cid = {}  # name -> container id Docker returned
        self.node = {}  # name -> full node id
        self.mu = threading.Lock()
        self.busy = {nm: threading.Lock() for nm in self.names}  # a driver read in progress
        self.down = set()  # killed, not started again yet
        self.paused = set()
        self.disconnected = set()
        self.blackhole = {nm: set() for nm in self.names}  # name -> names it drops
        # The routes every heal returns to. Mesh: none. Hub: every laptop
        # drops every other laptop for the whole run (they cannot reach
        # each other), so the hub is their only way to the room.
        self.base = {nm: set() for nm in self.names}
        self.exits = []  # (name, exit code) seen before each start
        self.faults = []  # {t, action, args, ok, detail}
        if topology == "hub":
            # n1 is the hub; every other node is a laptop: outbound only,
            # and cut off from every other laptop.
            self.hub = self.names[0]
            self.outbound = set(self.names[1:])
            for a in self.outbound:
                self.base[a] = self.outbound - {a}
                self.blackhole[a] = set(self.base[a])
        else:
            self.hub = None
            self.outbound = {self.names[-1]}  # no inbound route (N1)

    def routes_dir(self, nm):
        return os.path.join(self.out, "routes", nm)

    def create(self):
        for third in range(57, 120):
            subnet = "10.213.%d.0/24" % third
            name, err = self.owned.network(subnet)
            if name:
                self.net, self.subnet = name, subnet
                break
            if "overlap" not in err and "Pool" not in err:
                raise RuntimeError("docker network create: " + err.strip())
        if not self.net:
            raise RuntimeError("no free 10.213.x.0/24 subnet")
        base = self.subnet.split("/")[0].rsplit(".", 1)[0]
        for i, nm in enumerate(self.names):
            self.ip[nm] = "%s.%d" % (base, 11 + i)
        for nm in self.names:
            os.makedirs(self.routes_dir(nm), exist_ok=True)
            self.write_routes(nm)

        def make(nm):
            self.owned.creating(1)
            try:
                vol = self.owned.volume(nm)
                self.cid[nm] = self.owned.container([
                    "--name", self.owned.name(nm), "--hostname", nm, "--network", self.net, "--ip", self.ip[nm],
                    "--cap-add", "NET_ADMIN", "-v", vol + ":/a2p2", "-v", self.routes_dir(nm) + ":/chaos:ro",
                    self.image])
            finally:
                self.owned.creating(-1)

        parallel(make, self.names)
        self.log("network", self.net, self.subnet, "nodes", " ".join("%s=%s" % (k, v) for k, v in self.ip.items()))

    # -- commands inside a container

    def exec(self, nm, args, timeout=60):
        return sh(["docker", "exec", self.cid[nm]] + args, timeout=timeout)

    def a2p2(self, nm, *args, timeout=60):
        rc, out, err = self.exec(nm, ["a2p2"] + list(args), timeout=timeout)
        data = None
        if rc == 0:
            try:
                data = json.loads(out) if out.strip() else {}
            except ValueError:
                data = last_json(out)
        return rc, data, (err or out).strip()

    def at_terminal(self, nm, cmd, answers, timeout=90):
        """Run an a2p2 command that asks a person, on a pseudo-terminal made
        by busybox `script` inside the container, typing answers."""
        inner = "printf %s | script -q -c %s /dev/null" % (
            shlex.quote("".join(a + "\n" for a in answers)), shlex.quote(cmd))
        return sh(["docker", "exec", self.cid[nm], "sh", "-c", inner], timeout=timeout)

    def state(self, nm):
        rc, out, _ = sh(["docker", "inspect", "-f",
                         "{{.State.Running}} {{.State.Paused}} {{.State.ExitCode}} {{.State.Pid}} {{json .NetworkSettings.Networks}}",
                         self.cid[nm]])
        if rc != 0:
            return {}
        parts = out.strip().split(" ", 4)
        nets = json.loads(parts[4]) if len(parts) > 4 else {}
        return {"running": parts[0] == "true", "paused": parts[1] == "true", "exit": int(parts[2]),
                "pid": int(parts[3]), "ip": (nets.get(self.net) or {}).get("IPAddress")}

    def until(self, nm, pred, wait=10):
        """Polls the container's state until pred holds; returns the last state and whether it did."""
        deadline = time.monotonic() + wait
        while True:
            st = self.state(nm)
            if st and pred(st):
                return st, True
            if time.monotonic() > deadline:
                return st, False
            time.sleep(0.2)

    # -- faults: each is recorded as applied only once its effect is seen

    def record(self, action, args, ok, detail=""):
        self.faults.append({"t": round(now(), 2), "action": action, "args": args, "ok": ok, "detail": detail})
        self.log("fault", action, args, "applied" if ok else "NOT APPLIED", detail)
        return ok

    def write_routes(self, nm):
        path = os.path.join(self.routes_dir(nm), "blackhole")
        tmp = path + ".tmp"
        with open(tmp, "w") as f:
            for other in sorted(self.blackhole[nm]):
                f.write(self.ip[other] + "\n")
        os.replace(tmp, path)

    def apply_routes(self, nm):
        """Writes nm's routes and, if it runs, applies them and reads them
        back. Returns True (seen applied), False (failed) or None (down or
        paused: the entry point or unpause applies them)."""
        self.write_routes(nm)
        if nm in self.down or nm in self.paused:
            return None
        # On a loaded machine a docker exec can fail or time out without the
        # routes being wrong: try three times, and log why each try failed.
        want = {self.ip[o] for o in self.blackhole[nm]}
        for attempt in range(3):
            if attempt:
                time.sleep(2)
            rc, out, err = self.exec(nm, ["/usr/local/bin/chaos-routes.sh"], timeout=30)
            got = self.routes_now(nm)
            if got == want:
                return True
            self.log("routes on %s not applied (try %d): rc %s, %s; want %s, have %s" % (
                nm, attempt + 1, rc, (err or out or "").strip()[-200:], sorted(want), got))
        return False

    def routes_now(self, nm):
        rc, out, _ = self.exec(nm, ["ip", "route"], timeout=20)
        if rc != 0:
            return None
        return {l.split()[1] for l in out.splitlines() if l.startswith("blackhole ")}

    def kill(self, nm):
        with self.mu:
            if nm in self.paused or nm in self.down:
                return self.record("kill", [nm], False, "skipped: paused or down")
            self.down.add(nm)
        # A kill waits for a driver read on the node to finish (at most 30 s),
        # so a failed read cannot hide what the inbox showed.
        got = self.busy[nm].acquire(timeout=30)
        try:
            before = self.state(nm)
            sh(["docker", "kill", "-s", "KILL", self.cid[nm]])
            st, ok = self.until(nm, lambda s: not s["running"])
        finally:
            if got:
                self.busy[nm].release()
        return self.record("kill", [nm], ok and st.get("exit") == 137,
                           "pid %s gone, exit %s" % (before.get("pid"), st.get("exit")))

    def start(self, nm):
        st = self.state(nm)
        if st and not st["running"]:
            self.exits.append((nm, st["exit"]))
        self.write_routes(nm)
        sh(["docker", "start", self.cid[nm]])
        st2, ok = self.until(nm, lambda s: s["running"] and not s["paused"])
        with self.mu:
            self.down.discard(nm)
        return self.record("start", [nm], ok, "previous exit %s, pid %s" % (st.get("exit"), st2.get("pid")))

    def pause(self, nm):
        with self.mu:
            if nm in self.down or nm in self.paused:
                return self.record("pause", [nm], False, "skipped: paused or down")
            self.paused.add(nm)
        sh(["docker", "pause", self.cid[nm]])
        _, ok = self.until(nm, lambda s: s["paused"])
        return self.record("pause", [nm], ok)

    def unpause(self, nm):
        with self.mu:
            if nm not in self.paused:
                return False
        sh(["docker", "unpause", self.cid[nm]])
        _, ok = self.until(nm, lambda s: not s["paused"])
        with self.mu:
            self.paused.discard(nm)
        routes = self.apply_routes(nm)
        return self.record("unpause", [nm], ok and routes is not False)

    def disconnect(self, nm):
        with self.mu:
            if nm in self.disconnected:
                return self.record("disconnect", [nm], False, "skipped: already off")
            self.disconnected.add(nm)
        sh(["docker", "network", "disconnect", "-f", self.net, self.cid[nm]])
        _, ok = self.until(nm, lambda s: not s["ip"])
        return self.record("disconnect", [nm], ok)

    def connect(self, nm):
        with self.mu:
            if nm not in self.disconnected:
                return False
        sh(["docker", "network", "connect", "--ip", self.ip[nm], self.net, self.cid[nm]])
        _, ok = self.until(nm, lambda s: s["ip"] == self.ip[nm])
        with self.mu:
            self.disconnected.discard(nm)
        return self.record("connect", [nm], ok)

    def partition(self, side_a, side_b):
        for a in side_a:
            self.blackhole[a] |= set(side_b)
        for b in side_b:
            self.blackhole[b] |= set(side_a)
        seen = {nm: self.apply_routes(nm) for nm in self.names}
        # Each pair across the split is cut if at least one of the two drops
        # the other's packets (TCP then fails both ways); a node down or
        # paused gets its routes when it starts or wakes.
        uncut = [(a, b) for a in side_a for b in side_b if not (seen[a] or seen[b])]
        failed = [nm for nm, s in seen.items() if s is False]
        return self.record("partition", [side_a, side_b], not uncut and not failed,
                           "uncut pairs %s, failed %s" % (uncut, failed) if uncut or failed else "")

    def cut(self, a, b):
        """Cuts the pair a, b only (a laptop and its hub): both drop the other."""
        self.blackhole[a].add(b)
        self.blackhole[b].add(a)
        seen = {nm: self.apply_routes(nm) for nm in (a, b)}
        ok = (seen[a] or seen[b]) and False not in seen.values()
        return self.record("cut", [a, b], bool(ok), "" if ok else "routes seen %s" % seen)

    def mend(self, a, b):
        """Undoes cut(a, b), back to the routes the topology always has."""
        self.blackhole[a] = (self.blackhole[a] - {b}) | (self.base[a] & {b})
        self.blackhole[b] = (self.blackhole[b] - {a}) | (self.base[b] & {a})
        seen = {nm: self.apply_routes(nm) for nm in (a, b)}
        return self.record("mend", [a, b], False not in seen.values(), "routes seen %s" % seen
                           if False in seen.values() else "")

    def heal_partition(self):
        for nm in self.names:
            self.blackhole[nm] = set(self.base[nm])
        seen = {nm: self.apply_routes(nm) for nm in self.names}
        failed = [nm for nm, s in seen.items() if s is False]
        return self.record("heal", [], not failed, "failed %s" % failed if failed else "")

    def heal_all(self, keep_isolated=None):
        for nm in list(self.paused):
            self.unpause(nm)
        for nm in list(self.down):
            self.start(nm)
        for nm in list(self.disconnected):
            self.connect(nm)
        for nm in self.names:
            self.blackhole[nm] = set(self.base[nm])
        if keep_isolated:
            for other in self.names:
                if other != keep_isolated:
                    self.blackhole[keep_isolated].add(other)
                    self.blackhole[other].add(keep_isolated)
        bad = [nm for nm in self.names if self.apply_routes(nm) is not True]
        bad += [nm for nm in self.names if not self.state(nm).get("running") or self.state(nm).get("paused")
                or self.state(nm).get("ip") != self.ip[nm]]
        self.log("healed everything" + (" except %s (sabotage)" % keep_isolated if keep_isolated else ""),
                 "; NOT HEALED: %s" % sorted(set(bad)) if bad else "")
        return not bad


# --------------------------------------------------------------------------
# The fault schedule, made from the seed before anything runs


def make_schedule(seed, names, duration):
    """A list of (seconds from start, action, args). Every kind of fault
    appears at least once; episodes follow each other with short gaps, and
    extra kills fall on nodes that are not paused at that moment."""
    rng = random.Random("faults-%s" % seed)
    ev = []
    kinds = ["kill", "pause", "disconnect", "partition"]
    rng.shuffle(kinds)
    t = rng.uniform(3, 6)
    paused = []  # (node, start, end)
    i = 0
    while i < len(kinds) or t < duration - 5:
        kind = kinds[i] if i < len(kinds) else rng.choice(["kill", "kill", "pause", "disconnect", "partition"])
        i += 1
        nm = rng.choice(names)
        if kind == "kill":
            down = rng.uniform(2, 8)
            ev += [(t, "kill", [nm]), (t + down, "start", [nm])]
            t += down
        elif kind == "pause":
            d = rng.uniform(5, 15)
            ev += [(t, "pause", [nm]), (t + d, "unpause", [nm])]
            paused.append((nm, t, t + d))
            t += d
        elif kind == "disconnect":
            d = rng.uniform(5, 15)
            ev += [(t, "disconnect", [nm]), (t + d, "connect", [nm])]
            t += d
        else:
            order = names[:]
            rng.shuffle(order)
            half = len(order) // 2
            a, b = sorted(order[:half]), sorted(order[half:])
            d = rng.uniform(15, 30)
            victim = rng.choice(names)
            k = t + d * rng.uniform(0.2, 0.5)
            down = rng.uniform(2, 6)
            ev += [(t, "partition", [a, b]), (k, "kill", [victim]), (k + down, "start", [victim]),
                   (t + d, "heal", [])]
            t += d
        t += rng.uniform(1, 4)
    # Extra kills that overlap the episodes, about one per 30 s.
    for _ in range(max(1, int(duration // 30))):
        at = rng.uniform(5, max(6, duration - 10))
        nm = rng.choice(names)
        down = rng.uniform(1, 5)
        if any(p == nm and s - 1 <= at + down and at <= e + 1 for p, s, e in paused):
            continue
        busy = [x for x in ev if x[1] in ("kill", "start") and x[2] == [nm] and abs(x[0] - at) < 10]
        if busy:
            continue
        ev += [(at, "kill", [nm]), (at + down, "start", [nm])]
    ev.sort(key=lambda x: x[0])
    return [(round(a, 2), b, c) for a, b, c in ev]


def run_faults(cl, schedule, t0, stop):
    for at, action, args in schedule:
        while not stop.is_set() and now() - t0 < at:
            time.sleep(0.05)
        if stop.is_set():
            return
        try:
            if action == "kill":
                cl.kill(args[0])
            elif action == "start":
                if args[0] in cl.down:
                    cl.start(args[0])
            elif action == "pause":
                cl.pause(args[0])
            elif action == "unpause":
                cl.unpause(args[0])
            elif action == "disconnect":
                cl.disconnect(args[0])
            elif action == "connect":
                cl.connect(args[0])
            elif action == "partition":
                cl.partition(args[0], args[1])
            elif action == "heal":
                cl.heal_partition()
        except Exception as e:  # recorded as not applied, not fatal
            cl.record(action, args, False, "error: %r" % e)


# --------------------------------------------------------------------------
# Forming the room


def net_on(cl, nm):
    """Waits for the daemon on nm, then turns its network on (listening, or
    outbound only for a laptop) at a pseudo-terminal."""
    for _ in range(50):
        rc, st, _ = cl.a2p2(nm, "status", "--json")
        if rc == 0:
            cl.node[nm] = st["node"]
            break
        time.sleep(0.2)
    else:
        raise RuntimeError("daemon on %s did not answer" % nm)
    cmd = "a2p2 net on --outbound-only" if nm in cl.outbound else "a2p2 net on"
    rc, out, err = cl.at_terminal(nm, cmd, ["yes"])
    if rc != 0 or ("listening on" not in out and "outbound only" not in out):
        raise RuntimeError("net on %s: %s %s" % (nm, out, err))
    cl.log("net on", nm, "outbound only" if nm in cl.outbound else "listening", cl.node[nm][:8])


def confirm_at(cl, adm, qid, tries=1, events=None):
    """A person approves request qid on adm at a pseudo-terminal. After
    three refusals for not_caught_up they accept the risk (the second
    yes), which is recorded in events. On a hub (cl.topology "hub") they
    accept it at once: a hub whose members all dial out has nobody to
    check the room's log with after it restarts. Returns the parsed answer."""
    answers = ["yes", "yes"] if tries > 3 or cl.topology == "hub" else ["yes"]
    rc, out, err = cl.at_terminal(adm, "a2p2 confirm %s --json" % qid, answers)
    res = last_json(out) or {}
    override = len(answers) == 2 and "WARNING" in out
    if override and events is not None:
        events.append({"t": round(now(), 2), "what": "not_caught_up override", "node": adm, "request": qid})
    cl.log("confirm on", adm, qid, res.get("state"), res.get("reason", ""), res.get("effect", ""),
           "(override not_caught_up)" if override else "",
           "" if res else "rc %s: %r" % (rc, (out + err).replace("\r", "")[-400:]))
    return res


def admit(cl, nm, room_id, admins, token, wait=180, events=None, may_fail_join=False):
    """nm joins with token at a pseudo-terminal; the admins confirm every
    request for it until it is a member. Returns the request ids seen."""
    rc, out, err = cl.at_terminal(nm, "a2p2 join %s --no-wait" % token, ["yes"])
    if "accepted" not in out.lower() and "joined" not in out.lower():
        if may_fail_join:
            return None
        raise RuntimeError("join %s: %s %s" % (nm, out, err))
    cl.log("join", nm, "accepted on the joiner; waiting for the admins")
    return confirm_until_member(cl, nm, room_id, admins, wait, events)


def pending_for(cl, adm, room_id, nm):
    rc, qs, _ = cl.a2p2(adm, "confirm", "--json")
    return [q for q in (qs or {}).get("requests", [])
            if q.get("room") == room_id and q.get("node") == cl.node[nm]]


def confirm_until_member(cl, nm, room_id, admins, wait=180, events=None):
    deadline, tries = now() + wait, collections.Counter()
    while now() < deadline:
        if in_room(cl, nm, room_id, nm) and all(in_room(cl, a, room_id, nm) for a in admins):
            return sorted(tries)
        for adm in admins:
            for q in pending_for(cl, adm, room_id, nm):
                if q["fingerprint"].replace(" ", "") != cl.node[nm]:
                    raise RuntimeError("fingerprint of %s does not match its node id" % nm)
                tries[q["id"]] += 1
                # A person waits and asks again when the admin has not
                # caught up; after three refusals they accept the risk.
                confirm_at(cl, adm, q["id"], tries[q["id"]], events)
        time.sleep(2)
    raise RuntimeError("%s did not become a member" % nm)


def form_room(cl):
    log = cl.log
    for nm in cl.names:
        net_on(cl, nm)
    first = cl.names[0]
    rc, room, err = cl.a2p2(first, "room", "create", ROOM, "--json")
    if rc != 0:
        raise RuntimeError("room create: " + err)
    room_id = room["id"]
    log("room", room_id, "created on", first)
    members = [first]
    for nm in cl.names[1:]:
        # the first three admins, asked for (D113: an invite makes a member)
        role = "--admin" if len(members) < 3 else "--member"
        rc, inv, err = cl.a2p2(first, "invite", ROOM, role, "--json")
        if rc != 0:
            raise RuntimeError("invite: " + err)
        admit(cl, nm, room_id, members, inv["token"])
        members.append(nm)
        log("member", nm)
    wait_members(cl, cl.names, room_id, cl.names)
    for nm in cl.names:  # register the workload agent before anything is sent
        rc, _, err = cl.a2p2(nm, "level", "--as", AGENT, "--all-rooms", "all")
        if rc != 0:
            raise RuntimeError("level on %s: %s" % (nm, err))
        cl.a2p2(nm, "inbox", "--json", "--as", AGENT, "--room", ROOM)
    roles = room_members(cl, first, room_id)
    log("room formed:", ", ".join("%s %s" % (nm, "admin" if roles.get(cl.node[nm]) else "member") for nm in cl.names))
    return room_id


def wait_members(cl, readers, room_id, members, wait=120):
    """Every reader sees exactly members in the room."""
    want = {cl.node[m] for m in members}
    deadline = now() + wait
    while now() < deadline:
        if all(set(room_members(cl, nm, room_id)) == want for nm in readers):
            return True
        time.sleep(2)
    raise RuntimeError("membership did not converge on %s" % sorted(members))


def room_members(cl, nm, room_id):
    rc, rl, _ = cl.a2p2(nm, "room", "list", ROOM, "--json")
    for r in (rl or {}).get("rooms", []):
        if r["id"] == room_id:
            return {m["node"]: m.get("admin", False) for m in r["members"]}
    return {}


def in_room(cl, nm, room_id, who):
    return cl.node[who] in room_members(cl, nm, room_id)


# --------------------------------------------------------------------------
# The workload


class Book:
    """What the driver did and saw, for the checker."""

    def __init__(self):
        self.mu = threading.Lock()
        self.sends = []  # {node, kind, n, text, id?, ok, err, reply_to, t0, t1, wall0, wall1}
        self.drains = collections.defaultdict(list)  # node -> [entry...] from successful reads
        self.failed_drains = collections.Counter()
        self.acks = []  # {node, agent, id, handled}
        self.withdrawn = []  # {node, id, secret, ok, shown_before}
        self.replaced = []  # {node, id, text, ok, shown_before}
        # Each node's message numbers, given out and sent under that node's
        # lock, so that two threads sending on one node (the workload and a
        # scenario step) still write its numbers in order.
        self.counter = collections.Counter()
        self.node_mu = collections.defaultdict(threading.Lock)

    def add(self, field, item):
        with self.mu:
            getattr(self, field).append(item)

    def shown_elsewhere(self, key, author):
        with self.mu:
            return any(e.get("id") == key for nm, es in self.drains.items() if nm != author for e in es)


def send(cl, book, nm, kind, n=None, extra="", reply_to=None, replaces=None, text=None):
    """Sends as the workload agent on nm. Without n the node's next number
    is taken; the number and the send are under the node's lock."""
    with book.mu:
        mu = book.node_mu[nm]
    with mu:
        if n is None:
            with book.mu:
                book.counter[nm] += 1
                n = book.counter[nm]
        return _send(cl, book, nm, kind, n, extra, reply_to, replaces, text)


def _send(cl, book, nm, kind, n, extra, reply_to, replaces, text):
    if text is None:
        text = "%s %s %d%s" % (kind, nm, n, (" " + extra) if extra else "")
    args = ["send", "--json", "--as", AGENT, "--room", ROOM]
    if reply_to:
        args += ["--reply-to", reply_to]
    if replaces:
        args += ["--replaces", replaces]
    t0, wall0 = now(), time.time()
    rc, res, err = cl.a2p2(nm, *args, text, timeout=60)
    rec = {"node": nm, "kind": kind, "n": n, "text": text, "ok": rc == 0 and bool(res and res.get("id")),
           "id": (res or {}).get("id"), "err": "" if rc == 0 else err[-300:], "reply_to": reply_to,
           "replaces": replaces, "t0": round(t0, 2), "t1": round(now(), 2),
           "wall0": wall0, "wall1": time.time()}
    if not replaces:
        book.add("sends", rec)
    return rec


def without_repeats_for_list(entries):
    """What an inbox showed, without the repeats it owes: a message shown before
    its file list came stays unread, until a read shows it with the list or a
    note on it."""
    out, seen, waits = [], set(), set()
    for e in entries:
        key = e["key"]
        if key in waits:
            if not e.get("files_pending"):
                waits.discard(key)
            continue
        if e.get("files_pending") and key not in seen:
            waits.add(key)
        seen.add(key)
        out.append(e)
    return out


def drain(cl, book, nm, me):
    """Read the agent's inbox (and confirm it, as the CLI does), then report
    handled what may be: replies to us."""
    with cl.busy[nm]:
        rc, res, err = cl.a2p2(nm, "inbox", "--json", "--as", AGENT, "--room", ROOM, "--limit", "100", timeout=60)
        if rc != 0:
            # Refused before it ran (paused or stopped container): nothing was
            # shown or confirmed. Otherwise the read may have been confirmed
            # without the driver seeing it: this member's inbox result is
            # then inconclusive.
            if "is paused" not in err and "is not running" not in err:
                with book.mu:
                    book.failed_drains[nm] += 1
                cl.log("inbox read on %s failed partway (rc %s): %s" % (nm, rc, (err or "").strip()[-300:]))
            return None
        entries = (res or {}).get("entries", [])
        with book.mu:
            book.drains[nm].extend(entries)
        for e in entries:
            if e.get("kind") != "message":
                continue
            if me in (e.get("to") or []):
                rc, r, err = cl.a2p2(nm, "ack", "--json", "--as", AGENT, e["id"])
                if rc == 0 and r and r.get("handled"):
                    book.add("acks", {"node": nm, "agent": me, "id": e["id"], "handled": r["handled"],
                                      "t": round(now(), 2)})
        return res


def wait_shown(book, key, author, stop, wait=45, read=None):
    # Only makes the notice path likely; the checker decides from what the
    # inbox reads show whether it was exercised.
    """Waits until another member's agent was shown key, so that the replace
    or withdraw that follows has to reach it as a notice. The waiting agent
    keeps reading its own inbox (read): every member reaches this point at
    about the same moment, and if none read while waiting, each would wait
    for the others and no original would ever be shown."""
    deadline = now() + wait
    while now() < deadline and not stop.is_set():
        if book.shown_elsewhere(key, author):
            return True
        if read:
            read()
        time.sleep(0.5)
    return False


def workload(cl, book, nm, seed, duration, t0, stop, me, until_stop=False):
    """One node's agent: posts, questions, replies and reads, one replace
    and one withdraw (at 30 and 60 per cent of duration). With until_stop
    it carries on past duration until stop is set."""
    rng = random.Random("work-%s-%s" % (seed, nm))
    seen = []  # message ids this agent was shown, to reply to
    did_replace = did_withdraw = False

    def read():
        res = drain(cl, book, nm, me)
        for e in (res or {}).get("entries", []):
            if e.get("kind") == "message":
                seen.append(e["id"])

    while not stop.is_set() and (until_stop or now() - t0 < duration):
        time.sleep(rng.uniform(0.3, 1.5))
        frac = (now() - t0) / duration
        if not did_replace and frac > 0.3:
            did_replace = True
            r = send(cl, book, nm, "o", extra="original")
            if r["ok"]:
                shown = wait_shown(book, r["id"], nm, stop, read=read)
                new = "o %s %d replaced" % (nm, r["n"])
                x = send(cl, book, nm, "o", r["n"], replaces=r["id"], text=new)
                book.add("replaced", {"node": nm, "id": r["id"], "text": new, "ok": x["ok"], "err": x["err"],
                                      "shown_before": shown, "t": x["t0"]})
            continue
        if not did_withdraw and frac > 0.6:
            did_withdraw = True
            secret = "secret-%s-%08x" % (nm, rng.getrandbits(32))
            r = send(cl, book, nm, "s", extra=secret)
            if r["ok"]:
                shown = wait_shown(book, r["id"], nm, stop, read=read)
                x = send(cl, book, nm, "s", r["n"], replaces=r["id"], text="")
                book.add("withdrawn", {"node": nm, "id": r["id"], "secret": secret, "ok": x["ok"], "err": x["err"],
                                       "shown_before": shown, "t": x["t0"]})
            continue
        x = rng.random()
        if x < 0.55:
            send(cl, book, nm, "m")
        elif x < 0.70 and seen:
            send(cl, book, nm, "r", reply_to=rng.choice(seen[-20:]))
        else:
            read()


# --------------------------------------------------------------------------
# Settling and the snapshot


def history(cl, nm):
    out, before = [], None
    while True:
        args = ["history", "--json", "--room", ROOM, "-n", "500"]
        if before:
            args += ["--before", before]
        rc, res, err = cl.a2p2(nm, *args)
        if rc != 0:
            return None
        page = res.get("entries", [])
        out = page + out
        if len(page) < 500:
            return out
        before = page[0]["id"]


# The fields of an entry (localapi.Entry, what `history --json` and
# `inbox --json` return), each either the same on every member once the
# room has settled, or a description of the reading machine. A field in
# neither list stops the checker: a new field must be placed here, so it
# can neither break the comparison nor silently drop out of it.
# TestChaosCheckerKnowsEveryEntryField (internal/localapi) keeps the two
# lists equal to the struct's JSON names.
ENTRY_SHARED = (
    "key", "version", "edited", "kind", "id", "room", "from", "from_node", "changed_by", "to",
    "author_removed", "ask_handled", "parent", "thread", "parent_state", "created", "text",
    "choices", "files",
)
# from and to are written with the short machine id unless id_shared, so
# they are shared only while every member knows the same machines (true
# here: one room, ids that differ in their first bytes). files is
# compared without each file's state on this machine.
ENTRY_LOCAL = (
    "room_label",         # the room's label as shown here, told apart from this machine's other rooms
    "from_this_machine",  # the author is the reading machine; checked against from_node instead
    "id_shared",          # another machine known here has the same short id
    "late",               # this agent confirmed a later record of the author; checked on its own
    "skipped",            # this agent's level kept it out of its inbox
    "only_you",           # this unread entry names the reading agent alone
    "text_cut",           # this read's byte budget cut the text
    "completes",          # an earlier read of this agent had cut the text
    "files_pending",      # this machine does not hold the file list yet
    "files_note",         # why this machine will not get the file list
    "parent_line",        # the parent's first words, only if this machine holds its text
    "ids_full",           # another message held here shares a short id
    "request", "state", "reason",  # this agent's own send with files
)


class UnknownField(Exception):
    pass


def unknown_fields(e):
    return sorted(set(e) - set(ENTRY_SHARED) - set(ENTRY_LOCAL))


def record_key(e):
    """A record as every member should hold it: the shared fields of the
    entry. Raises UnknownField for a field in neither list."""
    unknown = unknown_fields(e)
    if unknown:
        raise UnknownField("entry field(s) %s are neither shared nor local: place each in ENTRY_SHARED or "
                           "ENTRY_LOCAL in scripts/chaos/chaos.py" % ", ".join(unknown))
    k = {f: e[f] for f in ENTRY_SHARED if f in e}
    if "files" in k:
        k["files"] = [{x: f[x] for x in f if x != "state"} for f in k["files"]]
    return json.dumps(k, sort_keys=True)


def final_sends(cl, book, names):
    """After the heal, every node writes once more, and that must reach all."""
    for nm in names:
        for _ in range(30):
            if send(cl, book, nm, "f", extra="final")["ok"]:
                break
            time.sleep(1)


def in_window(win, node, t):
    """win is {"node", "from", "to"} or None: whether node did something at
    driver time t inside it (what a removed member did while removed)."""
    return bool(win) and node == win["node"] and t is not None and win["from"] <= t <= win["to"]


def optional_ids(book_or_snap, win):
    """Messages that may or may not be held anywhere at the end: those the
    removed member sent while it was out of the room."""
    sends = book_or_snap.sends if hasattr(book_or_snap, "sends") else book_or_snap["sends"]
    return {s["id"] for s in sends if s.get("id") and in_window(win, s["node"], s["t0"])}


def drain_all(cl, book, nm, me):
    res = drain(cl, book, nm, me)
    while res and res.get("entries"):
        res = drain(cl, book, nm, me)
    return res


def settle(cl, book, me, timeout, log, win=None):
    """Drain and compare until every node holds the same records and every
    accepted message, or timeout. Returns seconds taken, or None."""
    t0 = now()
    expected = ({s["id"] for s in book.sends if s["ok"]} - {w["id"] for w in book.withdrawn}
                - optional_ids(book, win))
    while now() - t0 < timeout:
        parallel(lambda nm: drain_all(cl, book, nm, me[nm]), list(me))
        hs = {}
        parallel(lambda nm: hs.__setitem__(nm, history(cl, nm)), cl.names)
        if all(h is not None for h in hs.values()):
            try:
                sets = {nm: {record_key(e) for e in h} for nm, h in hs.items()}
            except UnknownField as e:
                log("settling stopped: %s" % e)  # the checker reports it from the snapshot
                return None
            keys = {nm: {e["key"] for e in h} for nm, h in hs.items()}
            same = len({frozenset(s) for s in sets.values()}) == 1
            missing = {nm: len(expected - k) for nm, k in keys.items()}
            log("settling: same records %s, missing accepted %s" % (same, missing))
            if same and not any(missing.values()):
                return now() - t0
        time.sleep(3)
    return None


def snapshot(cl, book, me, room_id, log, settled_at, plan=None):
    plan = plan or {}
    win = plan.get("window")
    snap = {"nodes": cl.names, "node_ids": cl.node, "agents": me, "room": room_id, "outbound": sorted(cl.outbound),
            "topology": cl.topology, "history": {}, "traces": {}, "logs": {}, "running": {}, "db_secrets": {},
            "waiting": {}}
    snap.update(plan)

    def last_read(nm):  # a last read: everything delivered is shown
        res = drain_all(cl, book, nm, me[nm])
        snap["waiting"][nm] = (res or {}).get("waiting", "read failed")

    parallel(last_read, list(me))
    snap.update({"sends": book.sends, "acks": book.acks, "withdrawn": book.withdrawn, "replaced": book.replaced,
                 "drains": dict(book.drains), "failed_drains": dict(book.failed_drains),
                 "exits": cl.exits, "faults": cl.faults})

    def node_state(nm):
        snap["history"][nm] = history(cl, nm)
        rc, out, err = sh(["docker", "logs", cl.cid[nm]])
        text = out + err
        with open(os.path.join(cl.out, "daemon-%s.log" % nm), "w") as f:
            f.write(text)
        snap["logs"][nm] = {"lines": text.count("\n"),
                            "panic": [l for l in text.splitlines() if "panic" in l or "fatal error" in l][:20],
                            "errors": sum(1 for l in text.splitlines() if '"level":"ERROR"' in l)}
        snap["running"][nm] = bool(cl.state(nm).get("running"))

    parallel(node_state, cl.names)
    # Handled reports: wait a little for the last acks to travel. A trace
    # that showed the report is not asked again; nodes are asked at once.
    deadline = now() + 90
    acks = [a for a in book.acks if not in_window(win, a["node"], a.get("t"))]
    traces = {}

    def trace_node(nm):
        for a in acks:
            k = "%s %s" % (nm, a["id"])
            if a["agent"] in [h["agent"] for h in ((traces.get(k) or {}).get("handled") or [])]:
                continue
            rc, t, _ = cl.a2p2(nm, "trace", "--json", a["id"])
            traces[k] = t if rc == 0 else None

    while True:
        parallel(trace_node, cl.names)
        short = sum(1 for a in acks for nm in cl.names if a["agent"] not in
                    [h["agent"] for h in ((traces.get("%s %s" % (nm, a["id"])) or {}).get("handled") or [])])
        if short == 0 or now() > deadline:
            break
        log("waiting for %d handled reports" % short)
        time.sleep(5)
    snap["traces"] = traces
    # Withdrawn text must be out of every file of the store once the daemon
    # has scrubbed it (every minute, DECISIONS D43). The files are read
    # every 10 s from the settle on; the run waits for a scrub only while
    # some file still holds the text, and at most SCRUB_WAIT seconds.
    secrets_ = [w["secret"] for w in book.withdrawn if w["ok"] and not in_window(win, w["node"], w.get("t"))]
    if secrets_:
        pat = "|".join(secrets_)

        def files(nm):
            # grep exits 0 (found) or 1 (not found); anything else is a
            # file that could not be read, and the node's scan counts as
            # unread (inconclusive), never as clean.
            rc, out, _ = cl.exec(nm, ["sh", "-c", "for f in /a2p2/a2p2.db*; do n=$(grep -c -E %s \"$f\"); "
                                      "printf '%%s %%s %%s\\n' \"$f\" \"$n\" $?; done" % shlex.quote(pat)])
            rows = [l.split() for l in out.splitlines()]
            ok = rc == 0 and rows and all(len(r) == 3 and r[1].isdigit() and r[2] in ("0", "1") for r in rows)
            snap["db_secrets"][nm] = {r[0]: int(r[1]) for r in rows} if ok else None

        while True:
            parallel(files, cl.names)
            left = sum(sum((f or {}).values()) for f in snap["db_secrets"].values())
            unread = any(f is None for f in snap["db_secrets"].values())
            if (not left and not unread) or now() >= settled_at + SCRUB_WAIT:
                break
            log("withdrawn text still in %d place(s) of the stores' files; waiting for the scrub" % left)
            time.sleep(min(10, max(1, settled_at + SCRUB_WAIT - now())))
    return snap


# --------------------------------------------------------------------------
# The checker


def notices_exercised(snap, which):
    """How many accepted replaces (or withdraws) some reader was shown the
    original of, as the inbox reads show: those whose notice is checked."""
    n = 0
    for x in snap[which]:
        if not x["ok"]:
            continue
        for es in snap["drains"].values():
            if any(e.get("id") == x["id"] and e.get("kind") == "message" and
                   (which == "withdrawn" or e.get("text") != x["text"]) for e in es):
                n += 1
                break
    return n


def evaluate(snap):
    """(violations, inconclusive): what the snapshot shows broken, and why
    it may not show enough to pass."""
    v, inc = [], []
    nodes = snap["nodes"]
    hist = snap["history"]
    agents = snap["agents"]
    hub = snap.get("topology") == "hub"
    workers = [nm for nm in nodes if nm in agents]  # nodes whose agent ran the workload
    win = snap.get("window")  # what the removed member did while removed
    for nm in nodes:
        if hist.get(nm) is None:
            v.append("%s: history could not be read" % nm)
    nodes_ok = [nm for nm in nodes if hist.get(nm) is not None]
    sends = snap["sends"]
    accepted = {s["id"]: s for s in sends if s["ok"]}
    optional = optional_ids(snap, win)
    # A withdraw whose command failed may or may not have been written:
    # such a message is expected neither present nor absent. So is one
    # the removed member made while it was out of the room.
    withdrawn = {w["id"] for w in snap["withdrawn"]}
    replaced = {r["id"]: r for r in snap["replaced"]}
    all_replaced = snap["replaced"]  # every attempt counts as text its author sent
    snap = dict(snap, withdrawn=[w for w in snap["withdrawn"] if not in_window(win, w["node"], w.get("t"))],
                replaced=[r for r in snap["replaced"] if not in_window(win, r["node"], r.get("t"))],
                acks=[a for a in snap["acks"] if not in_window(win, a["node"], a.get("t"))])
    for r in list(replaced.values()):
        if in_window(win, r["node"], r.get("t")):
            replaced[r["id"]] = dict(r, ok=False)  # its text is then not checked

    # -- Inconclusive: faults that did not happen, an empty run.
    faults = snap.get("faults") or []
    last_fault = max([f["t"] for f in faults] or [0])
    if hub:
        inc += hub_inconclusive(snap)
    else:
        for kind in ("kill", "pause", "disconnect", "partition"):
            if not any(f["action"] == kind and f["ok"] for f in faults):
                inc.append("no %s was seen applied" % kind)
        heals = sorted(f["t"] for f in faults if f["action"] == "heal")
        good_split = []
        for f in faults:
            if f["action"] != "partition" or not f["ok"]:
                continue
            end = next((h for h in heals if h >= f["t"]), last_fault)
            side = {nm: i for i, half in enumerate(f["args"]) for nm in half}
            sent = {side[s["node"]] for s in sends
                    if s["ok"] and s["node"] in side and f["t"] <= s["t0"] and s["t1"] <= end}
            if sent == {0, 1}:
                good_split.append(f["t"])
        if not good_split:
            inc.append("no partition was seen applied with an accepted send on both sides during it")
    for nm in workers:
        if not any(s["ok"] and s["node"] == nm and s["t0"] >= last_fault for s in sends):
            inc.append("%s had no accepted send after the last fault" % nm)
    if not any(s["ok"] and s["kind"] == "r" for s in sends):
        inc.append("no reply in a thread was accepted")
    if not snap["acks"]:
        inc.append("no handled report was made")
    if not any(r["ok"] for r in snap["replaced"]):
        inc.append("no replace was accepted")
    if not any(w["ok"] for w in snap["withdrawn"]):
        inc.append("no withdraw was accepted")
    if not notices_exercised(snap, "replaced"):
        inc.append("no reader was shown an original before its replace, so no replace notice was checked")
    if not notices_exercised(snap, "withdrawn"):
        inc.append("no reader was shown a message before its withdraw, so no withdraw notice was checked")
    for nm, n in (snap.get("failed_drains") or {}).items():
        if n:
            inc.append("%s: %d inbox read(s) failed partway, so its inbox cannot be checked for completeness" % (nm, n))
    if not nodes_ok:
        return v, inc

    # 0. Every field of every entry read is one the checker knows how to
    # compare (ENTRY_SHARED) or knows describes the reading machine
    # (ENTRY_LOCAL); from_this_machine names the reading machine.
    unknown = collections.Counter()
    for nm in nodes:
        wrong = []
        for e in (hist.get(nm) or []) + snap["drains"].get(nm, []):
            unknown.update(unknown_fields(e))
            if bool(e.get("from_this_machine")) != (e.get("from_node") == snap["node_ids"][nm]):
                wrong.append(e.get("key"))
        if wrong:
            v.append("%s: %d entries say from_this_machine wrongly for their author, e.g. %s" % (
                nm, len(wrong), wrong[:3]))
    if unknown:
        v.append("entries carry field(s) the checker does not know, so it cannot compare them: %s; place each "
                 "in ENTRY_SHARED or ENTRY_LOCAL in scripts/chaos/chaos.py" % ", ".join(sorted(unknown)))
        return v, inc
    # 1. The same records on every member, every field that is the same on
    # every machine (ENTRY_SHARED).
    sets = {nm: {record_key(e) for e in hist[nm]} for nm in nodes_ok}
    union = set().union(*sets.values())
    for nm in nodes_ok:
        lack = union - sets[nm]
        if lack:
            v.append("%s lacks %d record(s) another member holds, e.g. %s" % (nm, len(lack), sorted(lack)[:2]))
    # 2. Exactly once per member.
    for nm in nodes_ok:
        c = collections.Counter(e["key"] for e in hist[nm])
        dup = [k for k, x in c.items() if x > 1]
        if dup:
            v.append("%s holds %d message(s) more than once: %s" % (nm, len(dup), dup[:3]))
    # 3. Nothing a sender accepted is missing anywhere, and what is held is
    # what the driver sent (so the same corruption on every member shows).
    by_node = {nm: {e["key"]: e for e in hist[nm]} for nm in nodes_ok}
    attempted = collections.defaultdict(set)  # text -> nodes that tried to send it
    for s in sends:
        attempted[s["text"]].add(s["node"])
    for r in all_replaced:
        attempted[r["text"]].add(r["node"])
    inv = {v_: k for k, v_ in snap["node_ids"].items()}
    for nm in nodes_ok:
        held = by_node[nm]
        miss = sorted(set(accepted) - withdrawn - optional - set(held))
        if miss:
            v.append("%s is missing %d accepted message(s): %s" % (
                nm, len(miss), ", ".join("%s (%s)" % (m, accepted[m]["text"]) for m in miss[:5])))
        for key, e in held.items():
            author = inv.get(e.get("from_node"))
            if e.get("from") != agents.get(author):
                v.append("%s: %s is from %s on %s, not a workload agent" % (nm, key, e.get("from"), e.get("from_node")))
            if e.get("text") not in attempted or author not in attempted[e.get("text")]:
                v.append("%s: %s holds text %r that %s never sent" % (nm, key, e.get("text"), author))
            s = accepted.get(key)
            if not s:
                continue
            want = s["text"]
            if key in replaced:
                r = replaced[key]
                want = r["text"] if r["ok"] else None  # a failed replace may or may not have been written
            if want is not None and e.get("text") != want:
                v.append("%s: %s reads %r, but %r was sent" % (nm, key, e.get("text"), want))
            if e.get("from_node") != snap["node_ids"][s["node"]]:
                v.append("%s: %s names author %s, but %s sent it" % (nm, key, e.get("from_node"), s["node"]))
            try:
                created = iso_seconds(e["created"])
                if not (s["wall0"] - 2 <= created <= s["wall1"] + 2):
                    v.append("%s: %s was created at %s, outside its send" % (nm, key, e["created"]))
            except (KeyError, ValueError):
                v.append("%s: %s has no valid created time" % (nm, key))
            if s["kind"] == "r":
                parent = held.get(s["reply_to"]) or {}
                if e.get("parent") != s["reply_to"]:
                    v.append("%s: reply %s names parent %s, not %s" % (nm, key, e.get("parent"), s["reply_to"]))
                if parent and e.get("thread") != (parent.get("thread") or parent["key"]):
                    v.append("%s: reply %s is in thread %s, not its parent's" % (nm, key, e.get("thread")))
                if parent and e.get("to") != [parent.get("from")]:
                    v.append("%s: reply %s is addressed to %s, not the parent's author" % (nm, key, e.get("to")))
            elif e.get("to") or e.get("parent"):
                v.append("%s: room-wide post %s carries addressees or a parent" % (nm, key))
    # 4. Each author's messages in the author's order: in history, and in
    # the order the inbox showed them (arrival); nothing marked late.
    for nm in nodes_ok:
        last = {}
        for e in hist[nm]:
            m = TEXT_RE.match(e.get("text") or "")
            if m:
                a, n = m.group(2), int(m.group(3))
                if a in last and n <= last[a]:
                    v.append("%s: history shows %s's message %d after %d" % (nm, a, n, last[a]))
                last[a] = n
            if e.get("late"):
                v.append("%s: %s is marked late" % (nm, e["key"]))
    for nm in workers:
        entries = snap["drains"].get(nm, [])
        shown = collections.Counter()
        last = {}
        for e in without_repeats_for_list(entries):
            if e.get("late"):
                v.append("%s: inbox entry %s is marked late" % (nm, e["key"]))
            if e.get("kind") != "message":
                continue
            shown[e["key"]] += 1
            m = TEXT_RE.match(e.get("text") or "")
            if m:
                a, n = m.group(2), int(m.group(3))
                if a in last and n <= last[a]:
                    v.append("%s: inbox showed %s's message %d after %d" % (nm, a, n, last[a]))
                last[a] = max(n, last.get(a, 0))
        # A read whose command failed is not recorded, and a kill waits for
        # a read in progress, so nothing else can be shown here twice.
        dup = [k for k, x in shown.items() if x > 1]
        if dup:
            v.append("%s: inbox showed %d message(s) twice: %s" % (nm, len(dup), dup[:3]))
        if (snap.get("failed_drains") or {}).get(nm) or nm not in nodes_ok:
            continue  # inconclusive, said above
        mine = agents[nm]
        to = {e["key"]: e.get("to") or [] for e in hist[nm]}
        others = {i for i, s in accepted.items() if s["node"] != nm and (not to.get(i) or mine in to[i])
                  and must_show(snap, nm, s["t0"])} - withdrawn - optional
        unshown = others - set(shown)
        if unshown:
            v.append("%s: inbox never showed %d accepted message(s): %s" % (nm, len(unshown), sorted(unshown)[:3]))
    # 5. Every handled report arrived on every member.
    for a in snap["acks"]:
        for nm in nodes_ok:
            t = snap["traces"].get("%s %s" % (nm, a["id"]))
            if a["agent"] not in [h["agent"] for h in ((t or {}).get("handled") or [])]:
                v.append("%s: no handled report by %s for %s" % (nm, a["agent"], a["id"]))
    # 6. Withdrawn text is gone from history, from what readers are shown
    # after the notice, and from the store's files; a reader shown the
    # original is told. The replacement is what readers see in history and
    # in the inbox: a reader shown the original is shown the replacement.
    for w in snap["withdrawn"]:
        if not w["ok"]:
            continue
        for nm in nodes_ok:
            if any(e["key"] == w["id"] or w["secret"] in (e.get("text") or "") for e in hist[nm]):
                v.append("%s still shows withdrawn message %s in history" % (nm, w["id"]))
        for nm in workers:
            es = [e for e in snap["drains"].get(nm, []) if e.get("id") == w["id"]]  # a notice's key is its own record
            kinds = [e["kind"] for e in es]
            if "message" in kinds:
                notice = [i for i, k in enumerate(kinds) if k == "withdrawn"]
                if not notice:
                    v.append("%s: the agent was shown %s but never told it was withdrawn" % (nm, w["id"]))
                elif any(w["secret"] in (e.get("text") or "") for e in es[notice[0]:]):
                    v.append("%s: the inbox showed withdrawn text after the notice for %s" % (nm, w["id"]))
        for nm, files in (snap.get("db_secrets") or {}).items():
            if files is None:
                inc.append("%s: the store's files could not be read" % nm)
                continue
            for f, n in files.items():
                if n:
                    v.append("%s: withdrawn text is still in %s (%d line(s)) after the scrub" % (nm, f, n))
    for r in snap["replaced"]:
        if not r["ok"]:
            continue
        for nm in nodes_ok:
            got = [e.get("text") for e in hist[nm] if e["key"] == r["id"]]
            if got != [r["text"]]:
                v.append("%s shows %s as %r, not the replacement %r" % (nm, r["id"], got, r["text"]))
        for nm in workers:
            es = [e for e in snap["drains"].get(nm, []) if e.get("id") == r["id"]]
            if es and es[-1].get("text") != r["text"]:
                v.append("%s: the agent was last shown %s as %r, not the replacement" % (nm, r["id"], es[-1].get("text")))
            if any(e["kind"] == "message" and e.get("text") != r["text"] for e in es) and \
                    not any(e["kind"] == "replaced" for e in es):
                v.append("%s: the agent was shown the original of %s but never told it was replaced" % (nm, r["id"]))
    for nm, w in (snap.get("waiting") or {}).items():
        if w:
            v.append("%s: the inbox still waits for %s" % (nm, w))
    # 7. No daemon panicked; every daemon runs; kills were the only exits.
    for nm in nodes:
        if snap["logs"].get(nm, {}).get("panic"):
            v.append("%s logged a panic: %s" % (nm, snap["logs"][nm]["panic"][0][:200]))
        if not snap["running"].get(nm):
            v.append("%s is not running at the end" % nm)
    for nm, code in snap["exits"]:
        if code != 137:
            v.append("%s exited with %s, not by the kill (137)" % (nm, code))
    if hub:
        v += hub_violations(snap)
    return v, inc


def must_show(snap, nm, t):
    """Whether nm's agent must be shown a message sent at driver time t:
    always in a mesh run; in a hub run, inside nm's windows (from its
    admission, and not while it was out of the room)."""
    wins = (snap.get("inbox_windows") or {}).get(nm)
    if wins is None:
        return True
    return any(a <= t <= b for a, b in wins)


def summarize(snap, violations, inconclusive, extra):
    sends = snap["sends"]
    faults = snap.get("faults") or []
    applied = collections.Counter(f["action"] for f in faults if f["ok"])
    missed = collections.Counter(f["action"] for f in faults if not f["ok"])
    lines = ["a2p2 chaos run"]
    for k, val in extra.items():
        lines.append("%-22s %s" % (k, val))
    lines += [
        "%-22s %s" % ("faults applied", dict(applied)),
        "%-22s %s" % ("faults not applied", dict(missed) or "none"),
        "%-22s %d accepted of %d tried" % ("sends", sum(1 for s in sends if s["ok"]), len(sends)),
        "%-22s %d" % ("replies accepted", sum(1 for s in sends if s["ok"] and s["kind"] == "r")),
        "%-22s %d" % ("handled reports", len(snap["acks"])),
        "%-22s %d (notice checked: %d)" % ("replaced", sum(1 for r in snap["replaced"] if r["ok"]),
                                           notices_exercised(snap, "replaced")),
        "%-22s %d (notice checked: %d)" % ("withdrawn", sum(1 for w in snap["withdrawn"] if w["ok"]),
                                           notices_exercised(snap, "withdrawn")),
        "%-22s %s" % ("records per node", {nm: len(h or []) for nm, h in snap["history"].items()}),
        "%-22s %s" % ("failed reads", snap.get("failed_drains") or "none"),
        "%-22s %s" % ("daemon exits", dict(collections.Counter(c for _, c in snap["exits"]))),
        "%-22s %s" % ("error log lines", {nm: l["errors"] for nm, l in snap["logs"].items()}),
        "%-22s %s" % ("withdrawn text in files", {nm: sum((f or {}).values()) for nm, f in
                                                  (snap.get("db_secrets") or {}).items()} or "n/a"),
    ]
    if snap.get("topology") == "hub":
        rm = snap.get("removal") or {}
        lt, lf = removal_leaks(rm, sends) if rm.get("checkpoint") else ([], [])
        lines += [
            "%-22s %s" % ("hub episodes", ", ".join("%s %s" % (e["name"], "ok" if e["ok"] else "NOT DONE")
                                                     for e in snap.get("episodes") or [])),
            "%-22s %d" % ("not_caught_up overrides", sum(1 for e in snap.get("events") or []
                                                          if e.get("what") == "not_caught_up override")),
            "%-22s %s" % ("joins", {j["node"]: "member" if j.get("member") else "not a member"
                                    for j in snap.get("joins") or []}),
            "%-22s %s" % ("file fetches", {nm: g.get("ok") for f in snap.get("files") or []
                                           for nm, g in (f.get("fetch") or {}).items()}),
            "%-22s %s" % ("removal", "%s removed %s, leaks to it %d, from it %d, invited again %s" % (
                rm.get("node"), rm.get("removed"), len(lt), len(lf), rm.get("readmitted")) if rm else "did not run"),
            "%-22s %s" % ("blip", "%s held a marker %ss after its route to the hub came back" % (
                (snap.get("blip") or {}).get("node"), (snap.get("blip") or {}).get("latency"))),
        ]
    lines += [
        "",
        "violations: %d" % len(violations),
    ]
    lines += ["  - " + x for x in violations]
    lines += ["inconclusive: %d" % len(inconclusive)]
    lines += ["  - " + x for x in inconclusive]
    return "\n".join(lines) + "\n"


def verdict(violations, inconclusive):
    return 1 if violations else 3 if inconclusive else 0


# --------------------------------------------------------------------------
# Commands


def build(log, owned):
    rc, arch, err = sh(["docker", "version", "--format", "{{.Server.Arch}}"])
    if rc != 0:
        raise RuntimeError("docker is not available: " + err.strip())
    ctx = os.path.join(ROOT, ".chaos", "image-" + owned.run_id)
    os.makedirs(ctx, exist_ok=True)
    try:
        env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH=arch.strip())
        p = subprocess.run(["go", "build", "-trimpath", "-ldflags", "-s -w", "-o", os.path.join(ctx, "a2p2"),
                            "./cmd/a2p2"], cwd=ROOT, env=env, capture_output=True, text=True)
        if p.returncode != 0:
            raise RuntimeError("go build: " + p.stderr)
        for f in ("Dockerfile", "entry.sh", "routes.sh"):
            shutil.copy(os.path.join(HERE, f), ctx)
        tag = owned.image(ctx)
    finally:
        shutil.rmtree(ctx, ignore_errors=True)
    rc, size, _ = sh(["docker", "image", "inspect", "-f", "{{.Size}}", tag])
    log("image", tag, "%.1f MB" % (int(size.strip() or 0) / 1e6), "linux/%s" % arch.strip())
    return tag, int(size.strip() or 0)


def run_mesh(o, cl, log):
    """The mesh run: every node a member and an admin, one outbound only,
    a random fault schedule from the seed. Returns (snap, took, problems)."""
    schedule = make_schedule(o.seed, cl.names, o.duration)
    # Every kind of fault runs at least once, even in a short run.
    o.duration = max(o.duration, schedule[-1][0] + 3)
    with open(os.path.join(cl.out, "schedule.json"), "w") as f:
        json.dump(schedule, f, indent=1)
    for at, action, args in schedule:
        log("schedule %6.1fs %s %s" % (at, action, args))
    cl.create()
    t_form = now()
    room_id = form_room(cl)
    log("room formed in %.0fs" % (now() - t_form))
    me = {nm: "%s@%s" % (AGENT, cl.node[nm][:8]) for nm in cl.names}
    book = Book()
    stop = threading.Event()
    t0 = now()
    threads = [threading.Thread(target=run_faults, args=(cl, schedule, t0, stop), daemon=True)]

    def work(nm):
        try:
            workload(cl, book, nm, o.seed, o.duration, t0, stop, me[nm])
        except Exception as e:
            log("workload on", nm, "stopped:", repr(e))

    threads += [threading.Thread(target=work, args=(nm,), daemon=True) for nm in cl.names]
    for t in threads:
        t.start()
    for t in threads[1:]:
        t.join()
    stop.set()
    threads[0].join()
    log("workload and faults done after %.0fs" % (now() - t0))
    isolated = cl.names[1] if o.sabotage == "isolate" else None
    healed = cl.heal_all(keep_isolated=isolated)
    cl.faults.append({"t": round(now(), 2), "action": "heal-all", "args": [], "ok": healed, "detail": ""})
    # After the heal, every node writes once more and must reach all.
    final_sends(cl, book, cl.names)
    took = settle(cl, book, me, o.settle, log)
    log("settled in %.0fs" % took if took is not None else "did not settle in %ds" % o.settle)
    snap = snapshot(cl, book, me, room_id, log, now())
    inc = [] if healed or isolated else ["the final heal was not seen applied on every node"]
    return snap, took, inc


# --------------------------------------------------------------------------
# The hub run: one listening hub, laptops that only dial out and cannot
# reach each other (the deployment on a company network). Scripted
# episodes from the seed, each checked by what every member holds after.

HUB_JOINERS = 2  # laptops that join during the run, across a hub restart
FILE_BYTES = 9 * 1024 * 1024  # two chunks of core.FileChunk (8 MiB)
FOREVER = 1e9


def hub_invite(cl, room_id):
    rc, inv, err = cl.a2p2(cl.hub, "invite", ROOM, "--member", "--history", "--json")
    if rc != 0:
        raise RuntimeError("invite on the hub: " + err)
    return inv["token"]


def history_by_key(cl, nm):
    h = history(cl, nm)
    return None if h is None else {e["key"]: e for e in h}


def run_hub(o, cl, log):
    """Returns (snap, took, inconclusive)."""
    rng = random.Random("hub-%s" % o.seed)
    hub = cl.hub
    laptops = [nm for nm in cl.names if nm != hub]
    joiners = laptops[-HUB_JOINERS:]
    first = laptops[:-HUB_JOINERS]
    plan = {"events": [], "episodes": [], "joins": [], "files": [], "inbox_windows": {}, "window": None,
            "removal": None, "hub": hub, "laptops": laptops}
    events, episodes = plan["events"], plan["episodes"]
    cl.create()
    t_form = now()
    parallel(lambda nm: net_on(cl, nm), cl.names)
    rc, room, err = cl.a2p2(hub, "room", "create", ROOM, "--json")
    if rc != 0:
        raise RuntimeError("room create: " + err)
    room_id = room["id"]
    log("room", room_id, "created on the hub", hub)
    tokens = {nm: hub_invite(cl, room_id) for nm in first}
    parallel(lambda nm: admit(cl, nm, room_id, [hub], tokens[nm], events=events), first)
    wait_members(cl, [hub] + first, room_id, [hub] + first)
    me = {nm: "%s@%s" % (AGENT, cl.node[nm][:8]) for nm in laptops}
    for nm in first:
        rc, _, err = cl.a2p2(nm, "level", "--as", AGENT, "--all-rooms", "all")
        if rc != 0:
            raise RuntimeError("level on %s: %s" % (nm, err))
        cl.a2p2(nm, "inbox", "--json", "--as", AGENT, "--room", ROOM)
        plan["inbox_windows"][nm] = [[-FOREVER, FOREVER]]
    log("room formed in %.0fs: hub %s, laptops %s; joining later: %s" % (now() - t_form, hub, first, joiners))

    book = Book()
    stop = threading.Event()
    t0 = now()
    workers = []

    def start_work(nm):
        def work():
            try:
                workload(cl, book, nm, o.seed, o.duration, t0, stop, me[nm], until_stop=True)
            except Exception as e:
                log("workload on", nm, "stopped:", repr(e))
        t = threading.Thread(target=work, daemon=True)
        t.start()
        workers.append(t)

    for nm in first:
        start_work(nm)

    def pause_for(lo, hi):
        time.sleep(rng.uniform(lo, hi))

    def episode(name, ok, **detail):
        ep = dict(detail, name=name, ok=bool(ok), t=round(now(), 2))
        episodes.append(ep)
        log("episode", name, "done" if ok else "NOT DONE", json.dumps(detail, sort_keys=True)[:300])
        return ep

    # -- episodes

    def kill_member():
        v = rng.choice(first)
        ok = cl.kill(v)
        pause_for(2, 8)
        ok = cl.start(v) and ok
        episode("kill-member", ok, node=v)

    def split():
        # One laptop loses its route to the hub (a VPN drop) while both
        # sides write; the hub is killed and started inside the split.
        v = rng.choice(first)
        d = rng.uniform(15, 25)
        ok = cl.cut(v, hub)
        t_from = now()  # sends counted for the split start after the cut was seen
        time.sleep(2)
        # The cut laptop's agent may be waiting for its replace or withdraw
        # to be seen elsewhere, which the cut prevents: it also writes here.
        send(cl, book, v, "m", extra="during split")
        time.sleep(max(0, d * rng.uniform(0.3, 0.5) - 2))
        ok = cl.kill(hub) and ok
        pause_for(2, 5)
        ok = cl.start(hub) and ok
        time.sleep(max(0, t_from + d - now()))
        t_to = now()  # and end before the mend begins
        ok = cl.mend(v, hub) and ok
        episode("split", ok, node=v, start=round(t_from, 2), end=round(t_to, 2))

    def hub_down():
        # The hub and a laptop die together; another laptop sleeps.
        a, b = rng.sample(first, 2)
        ok = cl.kill(hub)
        ok = cl.kill(a) and ok
        ok = cl.pause(b) and ok
        pause_for(4, 8)
        ok = cl.start(hub) and ok
        ok = cl.start(a) and ok
        pause_for(1, 4)
        ok = cl.unpause(b) and ok
        episode("hub-down", ok, killed=a, paused=b)

    def hub_offline():
        ok = cl.disconnect(hub)
        pause_for(6, 12)
        ok = cl.connect(hub) and ok
        episode("hub-offline", ok)

    def files():
        sender = rng.choice(first)
        data = os.urandom(FILE_BYTES)
        sha = __import__("hashlib").sha384(data).hexdigest()
        host = os.path.join(cl.out, "file-%s.bin" % sender)
        with open(host, "wb") as f:
            f.write(data)
        inner = "/tmp/chaos-file.bin"
        rec = {"from": sender, "sha384": sha, "size": len(data), "id": None, "fetch": {}, "hub_killed": False}
        plan["files"].append(rec)
        if sh(["docker", "cp", host, "%s:%s" % (cl.cid[sender], inner)])[0] != 0:
            return episode("files", False, why="docker cp into the sender failed")
        with book.mu:
            mu = book.node_mu[sender]
        with mu:
            with book.mu:
                book.counter[sender] += 1
                n = book.counter[sender]
            text = "d %s %d file" % (sender, n)
            t_send, wall0 = now(), time.time()
            rc, res, err = cl.a2p2(sender, "send", "--json", "--as", AGENT, "--room", ROOM, "--file", inner, text)
            ans = res or {}
            eff = ans.get("message") or ""
            mid = eff if rc == 0 and ans.get("state") == "sent" and re.fullmatch(r"[0-9a-f]{64}", eff) else None
            book.add("sends", {"node": sender, "kind": "d", "n": n, "text": text, "ok": bool(mid), "id": mid,
                               "err": "" if mid else (err or json.dumps(ans))[-300:], "reply_to": None,
                               "replaces": None, "t0": round(t_send, 2), "t1": round(now(), 2),
                               "wall0": wall0, "wall1": time.time()})
        rec["id"] = mid
        if not mid:
            return episode("files", False, why="the send with a file did not go out: %s" % (err or ans))
        receivers = [nm for nm in first if nm != sender]
        rec["receivers"] = receivers

        def lists_file(e):
            return e.get("id") == mid and any(f.get("sha384") == sha for f in e.get("files") or [])

        def shown_with_file(nm):
            # An inbox can show the message before its file list arrives
            # (files_pending). It shows it again once the list is here; until
            # that read the thread tells, which marks nothing.
            if any(lists_file(e) for e in list(book.drains.get(nm, []))):
                return True
            if not any(e.get("id") == mid for e in list(book.drains.get(nm, []))):
                return False
            rc, res, _ = cl.a2p2(nm, "inbox", "--json", "--as", AGENT, "--thread", mid, timeout=30)
            return rc == 0 and any(lists_file(e) for e in (res or {}).get("entries") or [])

        deadline = now() + 90
        shown = {}
        while now() < deadline and len(shown) < len(receivers):
            for nm in receivers:
                if nm not in shown and shown_with_file(nm):
                    shown[nm] = True
            time.sleep(1)
        rec["shown"] = {nm: shown.get(nm, False) for nm in receivers}
        # The hub is killed, every receiver's agent asks for the file while
        # it is down, and the hub is started: the fetches must finish
        # through it once it is back.
        rec["hub_killed"] = cl.kill(hub)
        rec["hub_killed_at"] = round(now(), 2)

        def fetch(nm):
            try:
                fetch_one(nm)
            except Exception as e:  # recorded, so the receiver cannot drop out of the verdict
                rec["fetch"][nm] = {"ok": False, "err": "driver: %r" % e}

        def fetch_one(nm):
            t1 = now()
            rc, r, err = cl.a2p2(nm, "fetch", sha, "--as", AGENT, "--room", ROOM, "--message", mid, "--wait", "120",
                                 "--json", timeout=180)
            got = {"ok": False, "t0": round(t1, 2), "t1": round(now(), 2), "state": (r or {}).get("state"),
                   "err": "" if rc == 0 else err[-300:]}
            path = (r or {}).get("path")
            if rc == 0 and path:
                local = os.path.join(cl.out, "file-%s-got.bin" % nm)
                if sh(["docker", "cp", "%s:%s" % (cl.cid[nm], path), local])[0] == 0:
                    with open(local, "rb") as f:
                        got["sha384"] = __import__("hashlib").sha384(f.read()).hexdigest()
                    got["ok"] = got["sha384"] == sha
                    os.remove(local)
            rec["fetch"][nm] = got

        threads = [threading.Thread(target=fetch, args=(nm,), daemon=True) for nm in receivers]
        for t in threads:
            t.start()
        pause_for(3, 6)
        rec["hub_started_at"] = round(now(), 2)  # taken before the start is asked for
        rec["hub_started"] = cl.start(hub)
        for t in threads:
            t.join()
        os.remove(host)
        ok = all(rec["fetch"].get(nm, {}).get("ok") for nm in receivers)
        episode("files", ok and rec["hub_killed"], sender=sender, receivers=receivers,
                fetched={nm: rec["fetch"].get(nm, {}).get("ok") for nm in receivers})

    def joins():
        # Two laptops join while the hub restarts: the first's request is
        # waiting on the hub when it is killed; the second tries while the
        # hub is down and again after. Both invites were made before.
        j1, j2 = joiners
        tok = {j1: hub_invite(cl, room_id), j2: hub_invite(cl, room_id)}
        rec = {j: {"node": j} for j in joiners}
        plan["joins"] = [rec[j1], rec[j2]]
        rc, out, err = cl.at_terminal(j1, "a2p2 join %s --no-wait" % tok[j1], ["yes"])
        rec[j1]["accepted"] = "accepted" in out.lower() or "joined" in out.lower()
        deadline, before = now() + 30, []
        while now() < deadline and not before:
            before = [q["id"] for q in pending_for(cl, hub, room_id, j1)]
            time.sleep(0.5)
        rec[j1]["pending_before_kill"] = before
        killed = cl.kill(hub)
        rc, out, err = cl.at_terminal(j2, "a2p2 join %s --no-wait" % tok[j2], ["yes"], timeout=60)
        rec[j2]["while_down"] = {"rc": rc, "accepted": "accepted" in out.lower() or "joined" in out.lower(),
                                 "said": (out + err).replace("\r", "")[-300:]}
        pause_for(3, 6)
        started = cl.start(hub)
        deadline, after = now() + 30, []
        while now() < deadline and not after:
            after = [q["id"] for q in pending_for(cl, hub, room_id, j1)]
            time.sleep(0.5)
        rec[j1]["pending_after_restart"] = after
        if not rec[j2]["while_down"]["accepted"]:
            deadline = now() + 60
            while now() < deadline:
                rc, out, err = cl.at_terminal(j2, "a2p2 join %s --no-wait" % tok[j2], ["yes"], timeout=60)
                if "accepted" in out.lower() or "joined" in out.lower():
                    rec[j2]["accepted"] = True
                    break
                rec[j2]["retry_said"] = (out + err).replace("\r", "")[-300:]
                time.sleep(3)
        else:
            rec[j2]["accepted"] = True

        def member(j):
            try:
                confirm_until_member(cl, j, room_id, [hub], 120, events)
                rec[j]["member"] = True
                rec[j]["t_member"] = round(now(), 2)
            except RuntimeError as e:
                rec[j]["member"], rec[j]["why"] = False, str(e)

        parallel(member, [j for j in joiners if rec[j].get("accepted")])
        for j in joiners:
            if rec[j].get("member"):
                rc, _, err = cl.a2p2(j, "level", "--as", AGENT, "--all-rooms", "all")
                if rc != 0:
                    raise RuntimeError("level on %s: %s" % (j, err))
                drain(cl, book, j, me[j])  # its first read, recorded like every other
                plan["inbox_windows"][j] = [[rec[j]["t_member"] + 5, FOREVER]]
                start_work(j)
        episode("joins", killed and started and all(rec[j].get("member") for j in joiners)
                and bool(before) and set(before) <= set(after), **{j: rec[j] for j in joiners})

    def removal():
        # A laptop is cut off from the hub, removed by the hub while cut
        # off, mended, and must then get nothing new and pass nothing on;
        # then it is invited again and must catch up.
        c = rng.choice(first)
        rec = {"node": c}
        plan["removal"] = rec
        rec["t_cut"] = round(now(), 2)
        rec["cut"] = cl.cut(c, hub)
        time.sleep(3)
        rc, r, err = cl.a2p2(hub, "room", "remove", ROOM, cl.node[c], "--json")
        qid = (r or {}).get("request")
        ans, tries = {}, 0
        while qid and tries < 3 and ans.get("state") != "approved":
            tries += 1
            ans = confirm_at(cl, hub, qid, tries, events)
            if ans.get("state") != "approved":
                time.sleep(2)
        rec["t_removed"] = round(now(), 2)
        rec["removed"] = ans.get("state") == "approved"
        rec["confirm"] = ans or err[-300:]
        if not rec["removed"]:
            return episode("removal", False, **rec)
        # The removed laptop writes while it is out (beside its workload).
        for _ in range(2):
            send(cl, book, c, "x", extra="while removed")
        time.sleep(5)
        rec["mended"] = cl.mend(c, hub)
        # A connection that was open across the cut can stay silent for
        # minutes (the blip episode measures it); the laptop is restarted,
        # as after a sleep, so that it asks the hub at once.
        rec["restarted"] = cl.kill(c) and cl.start(c)
        rec["t_mended"] = round(now(), 2)
        # The window: a laptop that starts pulls its members at once (the
        # kill-member and blip episodes show it catching up in seconds),
        # so 30 s is several pulls refused by the hub. The hub logs a
        # refused machine that is in none of its rooms at Debug only, so
        # the refusals themselves cannot be seen from here.
        time.sleep(30)
        # Evidence that the hub was reachable from the removed laptop in
        # the window: its own net check reaches the hub's address.
        rc, nc, _ = cl.a2p2(c, "net", "check", "--json", timeout=60)
        rec["reached_hub"] = any(m.get("node") == cl.node[hub] and m.get("reached")
                                 for m in (nc or {}).get("members") or [])
        for _ in range(2):
            send(cl, book, c, "x", extra="while removed")
        time.sleep(10)
        rec["t_checkpoint"] = round(now(), 2)
        hs = {}
        members_now = [hub] + [nm for nm in laptops if nm in plan["inbox_windows"]]  # c included
        parallel(lambda nm: hs.__setitem__(nm, history_by_key(cl, nm)), members_now)
        # What each member held at the check, by key; the checker finds
        # the leaks in it (removal_leaks).
        rec["checkpoint"] = {nm: sorted(h) if h is not None else None for nm, h in hs.items()}
        rec["read"] = {nm: h is not None for nm, h in hs.items()}
        lt, lf = removal_leaks(rec, book.sends)
        log("removal check: %d leak(s) to %s, %d from it" % (len(lt), c, len(lf)))
        rec["others_sent_while_removed"] = sum(1 for s_ in book.sends if s_["ok"] and s_["node"] != c
                                               and rec["t_removed"] < s_["t0"] < rec["t_checkpoint"] - 5)
        rec["removed_sent_while_removed"] = sum(1 for s_ in book.sends if s_["ok"] and s_["node"] == c
                                                and rec["t_removed"] < s_["t0"])
        rec["hub_view"] = sorted(room_members(cl, hub, room_id))
        rec["removed_view"] = sorted(room_members(cl, c, room_id))
        # Invited again, with history.
        token = hub_invite(cl, room_id)
        try:
            admit(cl, c, room_id, [hub], token, wait=120, events=events)
            rec["readmitted"] = True
        except RuntimeError as e:
            rec["readmitted"], rec["why"] = False, str(e)
        rec["t_readmitted"] = round(now(), 2)
        plan["window"] = {"node": c, "from": rec["t_cut"], "to": rec["t_readmitted"] + 5}
        plan["inbox_windows"][c] = [[-FOREVER, rec["t_cut"] - 5], [rec["t_readmitted"] + 10, FOREVER]]
        episode("removal", rec["readmitted"] and rec["cut"] and rec["mended"] and all(rec["read"].values()),
                node=c, leaks_to=len(lt), leaks_from=len(lf))

    def blip():
        # A laptop loses its route to the hub for a few seconds, nothing
        # else happens (a VPN or Wi-Fi blip); another laptop then writes a
        # marker, and the run measures how long until the first laptop
        # holds it. Recorded, not a pass condition (the end-state checks
        # still require it).
        v, w = rng.sample(first, 2)
        rec = {"node": v, "writer": w}
        plan["blip"] = rec
        ok = cl.cut(v, hub)
        pause_for(5, 10)
        ok = cl.mend(v, hub) and ok
        t_m = now()
        r = send(cl, book, w, "m", extra="marker")
        rec["marker"] = r.get("id")
        rec["latency"] = None
        deadline = now() + 180
        while r["ok"] and now() < deadline:
            h = history_by_key(cl, v)
            if h and r["id"] in h:
                rec["latency"] = round(now() - t_m, 1)
                break
            time.sleep(2)
        episode("blip", ok and r["ok"], node=v, latency=rec["latency"])

    order = [kill_member, split, files, hub_down, hub_offline, blip]
    rng.shuffle(order)
    order += [joins, removal]
    log("hub episodes:", [f.__name__ for f in order])
    time.sleep(rng.uniform(3, 6))
    for ep in order:
        try:
            ep()
        except Exception as e:
            log("episode", ep.__name__, "failed:", repr(e))
            episode(ep.__name__, False, error=repr(e))
            raise
        time.sleep(rng.uniform(2, 5))
    stop.set()
    for t in workers:
        t.join()
    log("workload and episodes done after %.0fs" % (now() - t0))
    healed = cl.heal_all()
    cl.faults.append({"t": round(now(), 2), "action": "heal-all", "args": [], "ok": healed, "detail": ""})
    workers_now = [nm for nm in laptops if nm in plan["inbox_windows"]]
    final_sends(cl, book, workers_now)
    me_now = {nm: me[nm] for nm in workers_now}
    took = settle(cl, book, me_now, o.settle, log, win=plan["window"])
    log("settled in %.0fs" % took if took is not None else "did not settle in %ds" % o.settle)
    plan["members_end"] = {nm: sorted(room_members(cl, nm, room_id)) for nm in cl.names}
    plan["expected_members"] = sorted(cl.node[nm] for nm in [hub] + workers_now)
    snap = snapshot(cl, book, me_now, room_id, log, now(), plan)
    return snap, took, [] if healed else ["the final heal was not seen applied on every node"]


def removal_leaks(rm, sends):
    """At the check after the removal: messages others sent after it that
    the removed member holds, and messages it sent after it that another
    member holds. Times are the driver's: a send that began after the
    removal was approved on the hub."""
    sent = {s["id"]: s for s in sends if s.get("id")}
    c, t = rm["node"], rm["t_removed"]
    to, frm = [], []
    for nm, keys in sorted((rm.get("checkpoint") or {}).items()):
        for key in keys or []:
            s = sent.get(key)
            if not s or s["t0"] <= t:
                continue
            if nm == c and s["node"] != c:
                to.append("%s (%s, sent at %.1fs)" % (key[:16], s["text"], s["t0"]))
            if nm != c and s["node"] == c:
                frm.append("%s holds %s (%s, sent at %.1fs)" % (nm, key[:16], s["text"], s["t0"]))
    return to, frm


def hub_inconclusive(snap):
    """Why a hub run may not show enough to pass."""
    inc = []
    hub = snap["hub"]
    faults = snap.get("faults") or []
    eps = {e["name"]: e for e in snap.get("episodes") or []}
    for e in snap.get("episodes") or []:
        if not e["ok"]:
            inc.append("episode %s was not seen done: %s" % (e["name"], json.dumps(
                {k: x for k, x in e.items() if k not in ("name", "ok", "t")}, sort_keys=True)[:200]))
    if not any(f["action"] == "kill" and f["args"] == [hub] and f["ok"] for f in faults):
        inc.append("no kill of the hub was seen applied")
    if not any(f["action"] == "kill" and f["args"] != [hub] and f["ok"] for f in faults):
        inc.append("no kill of a laptop was seen applied")
    sends = [s for s in snap["sends"] if s["ok"]]
    sp = eps.get("split")
    if not sp or not sp["ok"]:
        inc.append("no split of a laptop from the hub was seen applied")
    else:
        mine = any(s["node"] == sp["node"] and sp["start"] <= s["t0"] and s["t1"] <= sp["end"] for s in sends)
        other = any(s["node"] != sp["node"] and sp["start"] <= s["t0"] and s["t1"] <= sp["end"] for s in sends)
        if not (mine and other):
            inc.append("the split had no accepted send on %s" % ("the cut laptop" if not mine else "another laptop"))
    for j in snap.get("joins") or []:
        if "pending_before_kill" in j and not j["pending_before_kill"]:
            inc.append("%s's join request was not seen waiting on the hub before the hub was killed" % j["node"])
    if not snap.get("joins"):
        inc.append("the joins across a hub restart did not run")
    rm = snap.get("removal")
    if not rm or "t_checkpoint" not in rm:
        if not rm or rm.get("removed") is not False:
            inc.append("the removal of a cut-off laptop did not reach its check")
    else:
        if not rm.get("others_sent_while_removed"):
            inc.append("no other laptop sent while %s was removed" % rm["node"])
        if not rm.get("removed_sent_while_removed"):
            inc.append("%s sent nothing while it was removed" % rm["node"])
        if rm.get("reached_hub") is False:
            inc.append("removed %s did not reach the hub in its window (net check)" % rm["node"])
        if not rm.get("restarted"):
            inc.append("removed %s was not seen restarted after the mend" % rm["node"])
    fl = snap.get("files") or []
    if not fl:
        inc.append("no message with a file was sent")
    for f in fl:
        if not f.get("id"):
            continue  # a violation
        spans = [nm for nm, g in (f.get("fetch") or {}).items()
                 if f.get("hub_killed") and f.get("hub_killed_at", FOREVER) <= g.get("t0", -1)
                 <= f.get("hub_started_at", -1) < g.get("t1", -1)]
        if not spans:
            inc.append("no fetch of %s's file was asked for while the hub was down" % f["from"])
    return inc


def hub_violations(snap):
    """What a hub run shows broken beyond the record checks."""
    v = []
    rm = snap.get("removal") or {}
    if rm.get("removed") is False:
        v.append("the hub could not remove %s while it was cut off: %s" % (rm["node"], str(rm.get("confirm"))[:200]))
    lt, lf = removal_leaks(rm, snap["sends"]) if rm.get("checkpoint") else ([], [])
    for x in lt:
        v.append("removed %s got a message sent after its removal: %s" % (rm["node"], x))
    for x in lf:
        v.append("a member got a message removed %s wrote after its removal: %s" % (rm["node"], x))
    if rm.get("checkpoint") and None in rm["checkpoint"].values():
        v.append("history could not be read at the check after the removal: %s" % sorted(
            nm for nm, k in rm["checkpoint"].items() if k is None))
    if rm.get("hub_view") and snap["node_ids"][rm["node"]] in rm["hub_view"]:
        v.append("the hub still listed %s as a member after removing it" % rm["node"])
    if rm.get("readmitted") is False:
        v.append("%s, removed, could not join again through the hub: %s" % (rm["node"], rm.get("why", "")[:200]))
    for j in snap.get("joins") or []:
        if j.get("pending_before_kill") and not set(j["pending_before_kill"]) <= set(j.get("pending_after_restart") or []):
            v.append("%s's join request waiting on the hub did not survive the hub's restart (before %s, after %s)" % (
                j["node"], j["pending_before_kill"], j.get("pending_after_restart")))
        if not j.get("member"):
            v.append("%s did not become a member through the hub: %s" % (
                j["node"], j.get("why") or j.get("retry_said") or "its join was not accepted"))
    for f in snap.get("files") or []:
        if not f.get("id"):
            v.append("%s's send with a file was not approved (sent on the laptop itself)" % f["from"])
            continue
        for nm, ok in sorted((f.get("shown") or {}).items()):
            if not ok:
                v.append("%s's agent was never shown %s's message with its file list within 90 s" % (nm, f["from"]))
        for nm in f.get("receivers") or []:
            if nm not in (f.get("fetch") or {}):
                v.append("%s has no result for its fetch of %s's file" % (nm, f["from"]))
        for nm, got in sorted((f.get("fetch") or {}).items()):
            if not got.get("ok"):
                v.append("%s could not fetch %s's file through the hub: state %s, sha384 %s, %s" % (
                    nm, f["from"], got.get("state"), "matches" if got.get("sha384") == f["sha384"] else
                    got.get("sha384", "none")[:16], got.get("err", "")[:200]))
    want = snap.get("expected_members")
    for nm, ms in sorted((snap.get("members_end") or {}).items()):
        if want is not None and ms != want:
            v.append("%s ends with members %s, not %s" % (nm, [m[:8] for m in ms], [m[:8] for m in want]))
    return v


def cmd_run(o):
    if o.nodes is None:
        o.nodes = 6 if o.topology == "hub" else 3
    stamp = datetime.datetime.now().strftime("%Y%m%d-%H%M%S")
    run_id = secrets.token_hex(4)
    out = os.path.abspath(o.out or os.path.join(ROOT, ".chaos", "%s-%s-seed%s-n%d" % (
        stamp, o.topology, o.seed, o.nodes)))
    os.makedirs(out, exist_ok=True)
    log = Log(os.path.join(out, "run.log"))
    log("run", run_id, "topology", o.topology, "seed", o.seed, "nodes", o.nodes, "duration", o.duration, "out", out)
    need = 3 + HUB_JOINERS + 1 if o.topology == "hub" else 3
    if o.nodes < need:
        log("need at least %d nodes" % need)
        return 2
    if o.topology == "hub" and o.sabotage:
        log("--sabotage is for the mesh run")
        return 2
    owned = Owned(run_id, log)
    cleaning = threading.Event()
    budget = threading.Timer(o.budget, lambda: os.kill(os.getpid(), signal.SIGTERM)) if o.budget else None

    def on_signal(signum, frame):
        if cleaning.is_set():
            log("signal %d during cleanup: ignored until cleanup ends" % signum)
            return
        raise Interrupted("signal %d" % signum)

    signal.signal(signal.SIGINT, on_signal)
    signal.signal(signal.SIGTERM, on_signal)
    status = 2
    cl = None
    t_start = now()
    try:
        if budget:
            budget.daemon = True
            budget.start()
        image, size = build(log, owned)
        cl = Cluster(owned, image, o.nodes, out, log, topology=o.topology)
        snap, took, inc_run = (run_hub if o.topology == "hub" else run_mesh)(o, cl, log)
        snap["meta"] = {"seed": o.seed, "nodes": o.nodes, "duration": o.duration, "settle": took,
                        "topology": o.topology, "sabotage": o.sabotage, "image_bytes": size, "run_id": run_id,
                        "wall": round(now() - t_start)}
        with open(os.path.join(out, "snapshot.json"), "w") as f:
            json.dump(snap, f, indent=1)
        violations, inconclusive = evaluate(snap)
        if took is None:
            violations.insert(0, "the room did not settle within %ds of the heal" % o.settle)
        inconclusive = inc_run + inconclusive
        summary = summarize(snap, violations, inconclusive, {
            "run": run_id, "topology": o.topology, "seed": o.seed, "nodes": o.nodes,
            "duration": "%.0fs" % o.duration,
            "settled after": "%.0fs" % took if took is not None else "no",
            "wall time": "%.0fs" % (now() - t_start),
            "image": "%.1f MB" % (size / 1e6), "sabotage": o.sabotage or "none", "out": out})
        with open(os.path.join(out, "summary.txt"), "w") as f:
            f.write(summary)
        print(summary)
        status = verdict(violations, inconclusive)
    except Interrupted as e:
        log("INTERRUPTED (%s): cleaning up" % e if not (budget and not budget.is_alive()) else
            "OVER BUDGET: the run took more than %ds (--budget); cleaning up" % o.budget)
        status = 2
    except Exception as e:
        log("RUN FAILED:", e)
        if cl:
            for nm, cid in cl.cid.items():
                rc, out_, err = sh(["docker", "logs", cid])
                with open(os.path.join(out, "daemon-%s.log" % nm), "w") as f:
                    f.write(out_ + err)
        status = 2
    finally:
        cleaning.set()
        if budget:
            budget.cancel()
        if o.keep:
            log("--keep: left in Docker:", json.dumps(owned.describe()))
        else:
            failures = owned.remove()
            for x in failures:
                log("CLEANUP FAILED:", x)
            if failures:
                status = status or 2
                if status == 3:
                    status = 2
            else:
                log("removed everything run", run_id, "created:", json.dumps(owned.describe()))
    log("exit status", status, "after %.0fs" % (now() - t_start))
    return status


def cmd_check(o):
    with open(os.path.join(o.dir, "snapshot.json")) as f:
        snap = json.load(f)
    if o.drop:
        node, author = o.drop.split(":")
        before = len(snap["history"][node])
        snap["history"][node] = [e for e in snap["history"][node]
                                 if not (TEXT_RE.match(e.get("text") or "") and
                                         TEXT_RE.match(e["text"]).group(2) == author)]
        print("dropped %d of %s's records from %s's copy" % (before - len(snap["history"][node]), author, node))
    if o.corrupt:
        key = next(e["key"] for e in snap["history"][snap["nodes"][0]] if (e.get("text") or "").startswith("m "))
        for nm in snap["nodes"]:
            for e in snap["history"][nm]:
                if e["key"] == key:
                    e["text"] = e["text"] + " (changed)"
        print("changed the text of %s the same way on every member" % key)
    if o.unverify:
        n = 0
        for f in snap.get("faults") or []:
            if f["action"] == o.unverify:
                f["ok"], n = False, n + 1
        print("marked %d %s fault(s) as not applied" % (n, o.unverify))
    if o.empty:
        snap["sends"], snap["acks"], snap["replaced"], snap["withdrawn"] = [], [], [], []
        snap["history"] = {nm: [] for nm in snap["nodes"]}
        snap["drains"], snap["traces"], snap["db_secrets"] = {}, {}, {}
        print("removed every send, read and record: a run in which nothing got through")
    if o.add_field:
        nm = snap["nodes"][-1]
        snap["history"][nm][0][o.add_field] = True
        print("added field %s to one entry of %s's copy" % (o.add_field, nm))
    if o.leak:
        rm = snap.get("removal") or {}
        late = [s for s in snap["sends"] if s.get("id") and s["node"] != rm.get("node")
                and s["t0"] > rm.get("t_removed", FOREVER)]
        if not late or not rm.get("checkpoint"):
            print("--leak needs a hub snapshot with a removal and a send after it")
            return 2
        rm["checkpoint"][rm["node"]] = sorted(set(rm["checkpoint"][rm["node"]] or []) | {late[0]["id"]})
        print("put %s, sent after the removal, into removed %s's copy at the check" % (late[0]["id"][:16], rm["node"]))
    if o.flip_local:
        nm = snap["nodes"][0]
        e = snap["history"][nm][0]
        e["from_this_machine"] = not e.get("from_this_machine")
        print("flipped from_this_machine of %s in %s's copy" % (e["key"], nm))
    violations, inconclusive = evaluate(snap)
    for title, xs in (("violations", violations), ("inconclusive", inconclusive)):
        print("%s: %d" % (title, len(xs)))
        for x in xs[:20]:
            print("  - " + x[:300])
        if len(xs) > 20:
            print("  ... and %d more" % (len(xs) - 20))
    return verdict(violations, inconclusive)


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = p.add_subparsers(dest="cmd", required=True)
    r = sub.add_parser("run")
    r.add_argument("--topology", choices=["mesh", "hub"], default="mesh",
                   help="mesh: every node listens but the last; hub: one hub, laptops that only dial out")
    r.add_argument("--nodes", type=int, help="3 for mesh, 6 for hub (one hub, three laptops, two that join later)")
    r.add_argument("--budget", type=float, default=0,
                   help="seconds; past them the run stops, cleans up and exits 2 (0: no limit)")
    r.add_argument("--duration", type=float, default=90, help="seconds of workload and faults")
    r.add_argument("--seed", default="1")
    r.add_argument("--settle", type=float, default=420, help="seconds the room may take to settle after the heal")
    r.add_argument("--out")
    r.add_argument("--sabotage", choices=["isolate"], help="break delivery on purpose: one node stays cut off")
    r.add_argument("--keep", action="store_true", help="leave this run's containers, volumes, network and image")
    c = sub.add_parser("check")
    c.add_argument("dir")
    c.add_argument("--drop", help="NODE:AUTHOR, delete AUTHOR's records from NODE's copy first")
    c.add_argument("--corrupt", action="store_true", help="change one message's text on every member first")
    c.add_argument("--unverify", choices=FAULTS, help="mark every fault of this kind as not applied first")
    c.add_argument("--empty", action="store_true", help="remove every send, read and record first")
    c.add_argument("--add-field", metavar="NAME", help="add a field the checker does not know to one entry first")
    c.add_argument("--flip-local", action="store_true", help="make one entry's from_this_machine wrong first")
    c.add_argument("--leak", action="store_true",
                   help="hub runs: give the removed member a message sent after its removal first")
    o = p.parse_args()
    sys.exit(cmd_run(o) if o.cmd == "run" else cmd_check(o))


if __name__ == "__main__":
    main()
