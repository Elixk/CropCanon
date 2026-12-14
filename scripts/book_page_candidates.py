"""Offline English PDF fragment audit. No database or model access.

Read JSON from stdin: pages (pdftotext -enc UTF-8, split on form feed),
pdf_sha256 and chunks ([id, content, existing locators]). Write JSONL to
stdout. Pages are 1-based; offsets are half-open Unicode code point ranges
in the original strings. Only the listed fragments are located.
"""
import hashlib
import json
import re
import sys
from collections import Counter


def digest(text):
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def normalize(text):
    chars, offsets = [], []
    for match in re.finditer(r"\S+", text):
        if chars:
            chars.append(" ")
            offsets.append(match.start() - 1)
        chars.extend(match.group())
        offsets.extend(range(match.start(), match.end()))
    return "".join(chars), offsets


def locate(pages, chunks, pdf_sha256):
    if not re.fullmatch("[0-9a-f]{64}", pdf_sha256):
        raise ValueError("invalid PDF fingerprint")
    counts = Counter()
    pending, probes = {}, set()
    seen = set()
    for key, text, existing in chunks:
        if not re.fullmatch(r"[a-zA-Z0-9_-]+", key) or key in seen:
            raise ValueError("invalid or duplicate chunk ID")
        seen.add(key)
        if existing:
            counts["existing"] += 1
            continue
        normalized, offsets = normalize(text)
        parts = []
        # Shorter overlapping probes veto conflicting page evidence.
        for start in range(0, len(normalized)-47, 24):
            piece = normalized[start:start+48]
            probes.add(piece)
            if start % 96 or start+96 > len(normalized):
                continue
            piece = normalized[start:start+96]
            if len(re.findall("[a-zA-Z]{4,}", piece)) < 6 or re.search(
                    r"https?|@|copyright|resource:|www\.", piece, re.I):
                continue
            probes.add(piece)
            parts.append((piece, offsets[start], offsets[start+95]+1))
        pending[key] = (digest(text), normalized, parts)

    # Index only requested spans. A second occurrence anywhere invalidates
    # the position, including repeated text on a single page.
    positions = {}
    for page, raw in enumerate(pages, 1):
        normalized, offsets = normalize(raw)
        for length in (48, 96):
            for j in range(len(normalized)-length+1):
                piece = normalized[j:j+length]
                if piece in probes:
                    positions[piece] = None if piece in positions else (
                        page, offsets[j], offsets[j+length-1]+1)

    records = []
    for key, (fingerprint, text, parts) in pending.items():
        evidence = {pos[0] for i in range(0, len(text)-47, 24)
                    if (pos := positions.get(text[i:i+48]))}
        spans = []
        for piece, start, end in parts:
            pos = positions.get(piece)
            if pos:
                page, left, right = pos
                evidence.add(page)
                spans.append(dict(chunk=[start, end], page=[left, right],
                                  sha256=digest(piece)))
        if len(evidence) > 1:
            counts["cross_page"] += 1
        elif len(spans) < 2:
            counts["insufficient"] += 1
        elif any(a["page"][1] > b["page"][0] for a, b in zip(spans, spans[1:])):
            counts["order_conflict"] += 1
        else:
            counts["candidate"] += 1
            records.append(dict(chunk_id=key, chunk_sha256=fingerprint,
                                pdf_sha256=pdf_sha256, page=next(iter(evidence)),
                                spans=spans))
    return records, counts


if __name__ == "__main__":
    data = json.load(sys.stdin.buffer)
    records, counts = locate(data["pages"], data["chunks"], data["pdf_sha256"])
    for record in records:
        print(json.dumps(record, separators=(",", ":")))
    print(json.dumps(counts), file=sys.stderr)
