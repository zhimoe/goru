import io
import unittest

from test_timings import summarize


class Timings(unittest.TestCase):
    def test_interleaved_failure(self):
        output = io.StringIO()
        events = [
            '{"Package":"a","Action":"output","Test":"one","Output":"detail\\n"}',
            '{"Package":"b","Action":"pass","Test":"one","Elapsed":1.5}',
            '{"Package":"a","Action":"fail","Test":"one","Elapsed":2}',
            '{"Package":"a","Action":"fail","Elapsed":3}',
        ]
        self.assertEqual(summarize(events, output), 1)
        report = output.getvalue()
        self.assertIn("detail", report)
        self.assertIn("3.000s  a", report)
        self.assertLess(report.index("a/one"), report.index("b/one"))
