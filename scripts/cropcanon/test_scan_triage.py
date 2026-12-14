"""Run with python -B -m unittest discover -s scripts/cropcanon."""
import json
import subprocess
import sys
import unittest
from pathlib import Path


def cli(text):
    return subprocess.run(
        [sys.executable, "-IB", str(Path(__file__).with_name("scan_triage.py"))],
        input=text.encode(), capture_output=True,
    )


class ScanTriageTests(unittest.TestCase):
    def test_ocr_and_manual_review(self):
        records = [
            {"metadata": {"parse_risk": "yes", "risk_reasons": json.dumps([
                "page_2:SCAN:image_area_ratio=1.00|vlm_unavailable",
                "page_2:SCAN:vlm_unavailable", "page_1:GARBLED:pua_span_garbled",
            ])}},
            {"metadata": {"risk_reasons": "['page_4:SCAN:vlm_unavailable']"}},
            {"metadata": {"risk_reasons": ["page_7:GRAPHIC:vlm_unavailable"]}},
            {"metadata": {"parse_risk": False, "risk_reasons": ["page_8:SCAN:x"]}},
            {"metadata": {"quarantine_tag_id": "parse_risk"}},
            {"metadata": {"parse_risk": "1", "risk_reasons": "page_3:SCAN:x;page_9:GARBLED:y"}},
        ]
        result = cli(json.dumps(records))
        self.assertEqual(result.returncode, 0)
        report = json.loads(result.stdout)
        self.assertEqual(report["counts"], dict(ocr_candidate=3, single_page_suspect=0,
                                                other_review=2, not_flagged=1))
        self.assertEqual(report["review"][0], dict(record=1, category="ocr_candidate", pages=[1, 2]))
        self.assertEqual(report["review"][-1]["pages"], [3, 9])

    def test_preflight_distinguishes_size_and_actual_page_count(self):
        template = "PDF 文件 private-title 疑似单页封面/预览页或空文档（{}），已拦截入库。"
        messages = [template.format("page_count=1 < 2"), template.format("size_bytes=4096 < 51200"),
                    template.format("page_count=10 < 12"), "single-page preview", "parse failed"]
        result = cli("\n".join(json.dumps(dict(parse_status="failed", error_message=msg,
                                              id="private-id")) for msg in messages))
        self.assertEqual(result.returncode, 0)
        self.assertNotIn(b"private", result.stdout + result.stderr)
        report = json.loads(result.stdout)
        self.assertEqual(report["counts"]["single_page_suspect"], 2)
        self.assertEqual(report["counts"]["other_review"], 3)
        self.assertEqual([r["record"] for r in report["review"]
                          if r["category"] == "single_page_suspect"], [1, 4])

    def test_false_flag_with_explicit_quarantine_and_nested_json(self):
        record = {"metadata": json.dumps({"parse_risk": "false", "quarantine_tag_id": "parse_risk",
                                         "risk_reasons": ["page_1:SCAN:vlm_unavailable"]})}
        self.assertEqual(json.loads(cli(json.dumps(record)).stdout)["counts"]["ocr_candidate"], 1)

    def test_bad_input_never_echoed_and_no_partial_output(self):
        for text in ['{}\nprivate', '[{}, "private"]', '{"metadata":"private"}', '']:
            result = cli(text)
            self.assertEqual(result.returncode, 2)
            self.assertFalse(result.stdout)
            self.assertNotIn(b"private", result.stderr)
