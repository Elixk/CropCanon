#!/usr/bin/env python3
"""Read-only PDF triage: python -IB scripts/cropcanon/scan_triage.py < redacted.jsonl

Input: one UTF-8 document object, a JSON array, or JSONL (parse_status,
error_message, metadata). Output: counts and 1-based input record numbers.
Keep the original ordering to trace a result. OCR pages are suggestions only;
single-page suspects require source review before any replacement.
"""
import json
import re
import sys


OCR_PAGE = re.compile(r"^page_([1-9]\d*):(?:SCAN|GARBLED)(?::|$)", re.I)
PAGE_COUNT = re.compile(r"\bpage_count\s*[:=]\s*(\d+)", re.I)
SINGLE_PAGE = re.compile(r"单页|仅一页|\b(?:single[- ]page|1 page)\b", re.I)


def reasons(value):
    # Match the legacy list and semicolon encodings in quarantine.parseReasons.
    if isinstance(value, str):
        value = value.strip()
        if value.startswith("[") and value.endswith("]"):
            try:
                value = json.loads(value)
            except json.JSONDecodeError:
                value = [v.strip(" '\"") for v in value[1:-1].split(",")]
        else:
            value = value.split(";")
    if not isinstance(value, list) or not all(isinstance(v, str) for v in value):
        raise ValueError
    return [v.strip() for v in value if v.strip()]


def classify(record):
    if not isinstance(record, dict):
        raise ValueError
    meta = record.get("metadata") or {}
    if isinstance(meta, str):
        meta = json.loads(meta)
    if not isinstance(meta, dict):
        raise ValueError
    if record.get("parse_status") == "failed":
        message = record.get("error_message") or ""
        count = PAGE_COUNT.search(message)
        # Preflight's generic "疑似单页" also appears on size-only failures.
        single = count[1] == "1" if count else (
            "size_bytes=" not in message and SINGLE_PAGE.search(message)
        )
        return ("single_page_suspect" if single else "other_review"), []

    details = reasons(meta.get("risk_reasons") or [])
    flag = str(meta.get("parse_risk", "")).strip().lower()
    tagged = str(meta.get("quarantine_tag_id", "")).strip().lower() == "parse_risk"
    if not (tagged or flag in {"true", "yes", "1"} or (not flag and details)):
        return "not_flagged", []
    pages = sorted({int(m[1]) for reason in details if (m := OCR_PAGE.match(reason))})
    return ("ocr_candidate" if pages else "other_review"), pages


def report(text):
    try:
        data = json.loads(text)
        records = data if isinstance(data, list) else [data]
    except json.JSONDecodeError:
        records = [json.loads(line) for line in text.splitlines() if line.strip()]
        if not records:
            raise ValueError
    counts = dict(ocr_candidate=0, single_page_suspect=0, other_review=0, not_flagged=0)
    review = []
    for index, record in enumerate(records, start=1):
        category, pages = classify(record)
        counts[category] += 1
        if category != "not_flagged":
            review.append(dict(record=index, category=category, pages=pages))
    return dict(counts=counts, review=review)


if __name__ == "__main__":
    try:
        result = report(sys.stdin.buffer.read().decode("utf-8-sig"))
    except (ValueError, TypeError, RecursionError):
        print("Invalid input: expected UTF-8 JSON or JSONL document records.", file=sys.stderr)
        sys.exit(2)
    print(json.dumps(result))
