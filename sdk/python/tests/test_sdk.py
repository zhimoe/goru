import os
import unittest

from goru_sdk import GoruSubprocessClient


class TestGoruSubprocessSDK(unittest.TestCase):
    def test_rpc_initialize_session_and_doctor(self) -> None:
        binary = os.environ.get("GORU_TEST_BIN", "goru")
        with GoruSubprocessClient(binary=binary, extra_args=["--no-session", "--no-mcp"]) as client:
            info = client.initialize()
            self.assertEqual(info["name"], "goru")
            self.assertEqual(info["version"], "2.0.0")

            sess = client.create_session("python-sdk-test")
            self.assertTrue(sess["id"])

            doc = client.doctor()
            self.assertGreater(doc["active_tools"], 0)
            self.assertIsInstance(client.audit_list(sess["id"]), list)


if __name__ == "__main__":
    unittest.main()
