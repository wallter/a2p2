"""Exercise request counts with Docker log snapshots and no containers."""

import json
import unittest
from unittest.mock import patch

import bench_net


def request(status, route="/p/v3/pull", **fields):
    return json.dumps(dict(msg="peer request", route=route, status=status, **fields)) + "\n"


class RequestCounts(unittest.TestCase):
    def setUp(self):
        self.topo = bench_net.Topo(None, None, None, "test", "local", 1, [], None, None, False)
        self.topo.cid["n1"] = "test"

    @patch.object(bench_net, "sh")
    def test_new_output_on_both_streams(self, sh):
        earlier = request(429)
        out = request(200) + request(0, outcome="canceled")
        err = earlier + request(503) + request(429, "/p/files")
        sh.side_effect = [(0, "", earlier), (0, out, err), (0, out, err)]
        self.topo.requests()
        counts = self.topo.requests()
        self.assertEqual(counts["n1"], {"pull 200": 1, "pull canceled": 1, "pull 503": 1, "files 429": 1})
        self.assertEqual(bench_net.request_totals(counts), {
            "pull_requests": 3, "pull_canceled": 1, "pull_503": 1, "file_requests": 1, "http_429": 1,
        })
        self.assertFalse(self.topo.requests()["n1"])

    @patch.object(bench_net, "sh")
    def test_plain_daemon_skips_log_reads(self, sh):
        self.topo.plain = True
        self.assertEqual(self.topo.requests(), {})
        sh.assert_not_called()

    @patch.object(bench_net, "sh")
    def test_failed_or_truncated_log_is_reported(self, sh):
        sh.side_effect = [(0, request(200), ""), (124, "", "timeout"), (0, "", "")]
        self.topo.requests()
        with self.assertRaisesRegex(RuntimeError, "exit 124"):
            self.topo.requests()
        with self.assertRaisesRegex(RuntimeError, "shrank"):
            self.topo.requests()


if __name__ == "__main__":
    unittest.main()
