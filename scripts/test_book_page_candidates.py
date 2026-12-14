import json
import unittest

from book_page_candidates import digest, locate


A = " ".join(["alpha"] * 16) + "x"
B = " ".join(["bravo"] * 16) + "y"


class BookPageTest(unittest.TestCase):
    def check(self, pages, reason, existing=None):
        records, counts = locate(pages, [["c1", A+B, existing]], digest("pdf"))
        self.assertEqual(counts, {reason: 1})
        return records

    def test_offsets(self):
        raw = "中文 " + (A+B).replace(" ", "\n  ")
        records = self.check(["", raw], "candidate")
        self.assertEqual(records[0]["page"], 2)
        self.assertNotIn("alpha", json.dumps(records))
        for span in records[0]["spans"]:
            part = raw[slice(*span["page"])]
            self.assertEqual(" ".join(part.split()), (A+B)[slice(*span["chunk"])])

    def test_conflicts(self):
        self.check([A, B], "cross_page")
        self.check([B+A], "order_conflict")
        self.check([A+B, A+B], "insufficient")
        self.check([A+B+A+B], "insufficient")
        self.check([A], "insufficient")
        self.check([A+B], "existing", [{"page": 1}])

    def test_duplicate_id(self):
        with self.assertRaises(ValueError):
            locate([], [["id", A, []]] * 2, digest("pdf"))
