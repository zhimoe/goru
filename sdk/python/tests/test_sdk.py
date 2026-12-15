import os
import unittest

from mote_sdk import MoteSubprocessClient


class TestMoteSubprocessSDK(unittest.TestCase):
    def test_rpc_initialize_session_and_doctor(self) -> None:
        binary = os.environ.get("MOTE_TEST_BIN", "mote")
        with MoteSubprocessClient(binary=binary, extra_args=["--no-session", "--no-mcp"]) as client:
            info = client.initialize()
            self.assertEqual(info["name"], "mote")
            self.assertEqual(info["version"], "2.0.2")

            sess = client.create_session("python-sdk-test")
            self.assertTrue(sess["id"])

            doc = client.doctor()
            self.assertGreater(doc["active_tools"], 0)
            self.assertIsInstance(client.audit_list(sess["id"]), list)


if __name__ == "__main__":
    unittest.main()
