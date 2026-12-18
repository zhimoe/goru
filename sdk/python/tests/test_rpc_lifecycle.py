import sys
import unittest
from unittest.mock import patch

from mote_sdk import MoteSubprocessClient


class TestRPC(unittest.TestCase):
    def child(self, code):
        import subprocess

        original = subprocess.Popen
        with patch(
            "mote_sdk.client.subprocess.Popen",
            side_effect=lambda args, **kwargs: original([sys.executable, "-c", code], **kwargs),
        ):
            return MoteSubprocessClient()

    def test_eof_wakes_request(self):
        with self.child("input()") as client:
            with self.assertRaisesRegex(RuntimeError, "closed"):
                client.call("doctor", timeout=5)
            self.assertFalse(client._pending)

    def test_timeout_drops_waiter(self):
        with self.child("input(); input()") as client:
            with self.assertRaises(TimeoutError):
                client.call("doctor", timeout=0.05)
            self.assertFalse(client._pending)
