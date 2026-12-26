#!/usr/bin/env python3
"""Docker-free tests of the hub run's verdicts (chaos.py): small snapshots
made here, each with one thing wrong, must give a violation or an
inconclusive reason. Run by `make pipeline-test` (in `make check`)."""

import copy
import os
import sys
import unittest
from unittest.mock import Mock

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import chaos  # noqa: E402


def send(node, n, t0, t1=None, kind="m"):
    return {"node": node, "kind": kind, "n": n, "text": "%s %s %d" % (kind, node, n), "ok": True,
            "id": "%s-%d" % (node, n), "t0": t0, "t1": t1 if t1 is not None else t0 + 0.5}


def good():
    """A hub snapshot whose episodes all passed."""
    sends = [send("n2", 1, 10), send("n3", 1, 30), send("n3", 2, 31), send("n2", 2, 32),
             send("n5", 1, 120), send("n3", 3, 130), send("n4", 1, 131)]
    return {
        "topology": "hub", "hub": "n1", "nodes": ["n1", "n2", "n3", "n4", "n5", "n6"],
        "node_ids": {n: n * 4 for n in ["n1", "n2", "n3", "n4", "n5", "n6"]},
        "sends": sends,
        "faults": [{"t": 20, "action": "kill", "args": ["n1"], "ok": True},
                   {"t": 40, "action": "kill", "args": ["n3"], "ok": True}],
        "episodes": [{"name": n, "ok": True, "t": 1} for n in
                     ("kill-member", "split", "files", "hub-down", "hub-offline", "blip", "joins", "removal")]
        + [],
        "joins": [{"node": "n5", "member": True, "pending_before_kill": ["q1"], "pending_after_restart": ["q1"]},
                  {"node": "n6", "member": True}],
        "files": [{"from": "n4", "id": "f1", "sha384": "aa", "receivers": ["n2", "n3"], "hub_killed": True,
                   "hub_killed_at": 50, "hub_started_at": 55, "shown": {"n2": True, "n3": True},
                   "fetch": {"n2": {"ok": True, "t0": 51, "t1": 56, "sha384": "aa"},
                             "n3": {"ok": True, "t0": 51, "t1": 57, "sha384": "aa"}}}],
        "removal": {"node": "n2", "t_removed": 100, "restarted": True, "readmitted": True, "removed": True,
                    "t_checkpoint": 140, "others_sent_while_removed": 3, "removed_sent_while_removed": 1,
                    "hub_view": ["n1" * 4, "n3" * 4],
                    "checkpoint": {"n1": ["n2-1", "n3-1", "n3-3"], "n2": ["n2-1", "n2-2", "n3-1"],
                                   "n3": ["n3-1", "n3-3"], "n5": ["n5-1", "n3-3"]}},
    }


def split_episode(snap, start, end, node="n3"):
    for e in snap["episodes"]:
        if e["name"] == "split":
            e.update(node=node, start=start, end=end)
    return snap


class Repeats(unittest.TestCase):
    def shown(self, *entries):
        es = [{"key": k, "files_pending": p} if p else {"key": k} for k, p in entries]
        return [e["key"] for e in chaos.without_repeats_for_list(es)]

    def test_a_message_comes_again_until_its_file_list_is_there(self):
        self.assertEqual(self.shown(("a", True), ("b", False), ("a", True), ("a", False)), ["a", "b"])

    def test_any_other_repeat_stays_for_the_check(self):
        self.assertEqual(self.shown(("a", False), ("a", False)), ["a", "a"])
        self.assertEqual(self.shown(("a", True), ("a", False), ("a", False)), ["a", "a"])
        self.assertEqual(self.shown(("a", False), ("a", True)), ["a", "a"])


class Workload(unittest.TestCase):
    def test_withdraw_passes_explicit_empty_argument(self):
        cluster = Mock(spec=chaos.Cluster)
        cluster.a2p2.return_value = (0, {"id": "edit"}, "")
        chaos.send(cluster, chaos.Book(), "n1", "s", replaces="original", text="")
        self.assertEqual(cluster.a2p2.call_args.args[-3:], ("--replaces", "original", ""))


class HubVerdicts(unittest.TestCase):
    def verdict(self, snap):
        return chaos.hub_violations(snap), chaos.hub_inconclusive(snap)

    def test_a_good_snapshot_passes(self):
        snap = split_episode(good(), 29.9, 32.6)
        v, inc = self.verdict(snap)
        self.assertEqual(v, [])
        self.assertEqual(inc, [])

    def test_a_failed_disconnect_is_inconclusive(self):
        snap = split_episode(good(), 29.9, 32.6)
        for e in snap["episodes"]:
            if e["name"] == "hub-offline":
                e["ok"] = False
        _, inc = self.verdict(snap)
        self.assertTrue(any("hub-offline" in x for x in inc), inc)

    def test_a_missing_fetch_result_is_a_violation(self):
        snap = split_episode(good(), 29.9, 32.6)
        del snap["files"][0]["fetch"]["n3"]
        v, _ = self.verdict(snap)
        self.assertTrue(any("n3 has no result" in x for x in v), v)

    def test_a_wrong_copy_is_a_violation(self):
        snap = split_episode(good(), 29.9, 32.6)
        snap["files"][0]["fetch"]["n2"].update(ok=False, sha384="bb")
        v, _ = self.verdict(snap)
        self.assertTrue(any("n2 could not fetch" in x for x in v), v)

    def test_a_split_with_sends_only_outside_it_is_inconclusive(self):
        # n3's sends start before the cut was seen or end after the mend began.
        snap = split_episode(good(), 30.2, 31.2)
        _, inc = self.verdict(snap)
        self.assertTrue(any("split had no accepted send" in x for x in inc), inc)

    def test_a_late_joiner_holding_what_the_removed_laptop_wrote_after_is_a_violation(self):
        snap = split_episode(good(), 29.9, 32.6)
        snap["sends"].append(send("n2", 3, 110))
        snap["removal"]["checkpoint"]["n5"].append("n2-3")
        v, _ = self.verdict(snap)
        self.assertTrue(any("n5 holds n2-3" in x for x in v), v)

    def test_the_removed_laptop_holding_a_later_message_is_a_violation(self):
        snap = split_episode(good(), 29.9, 32.6)
        snap["removal"]["checkpoint"]["n2"].append("n3-3")
        v, _ = self.verdict(snap)
        self.assertTrue(any("removed n2 got a message" in x for x in v), v)

    def test_a_join_request_lost_across_the_restart_is_a_violation(self):
        snap = split_episode(good(), 29.9, 32.6)
        snap["joins"][0]["pending_after_restart"] = []
        v, _ = self.verdict(snap)
        self.assertTrue(any("did not survive the hub's restart" in x for x in v), v)

    def test_no_kill_of_the_hub_is_inconclusive(self):
        snap = split_episode(good(), 29.9, 32.6)
        snap["faults"] = [f for f in snap["faults"] if f["args"] != ["n1"]]
        _, inc = self.verdict(snap)
        self.assertTrue(any("no kill of the hub" in x for x in inc), inc)

    def test_what_the_removed_laptop_did_while_out_is_optional(self):
        win = {"node": "n2", "from": 95, "to": 125}
        snap = good()
        self.assertEqual(chaos.optional_ids(snap, win), set())
        snap = copy.deepcopy(snap)
        snap["sends"].append(send("n2", 3, 110))
        self.assertEqual(chaos.optional_ids(snap, win), {"n2-3"})
        self.assertFalse(chaos.in_window(win, "n3", 110))


if __name__ == "__main__":
    unittest.main()
