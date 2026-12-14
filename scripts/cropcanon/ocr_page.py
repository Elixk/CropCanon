#!/usr/bin/env -S python3 -IB
"""Read one PDF from stdin; ocr_page.py PAGE emits UTF-8 {"text": "..."}.

Install this file executable (LF endings) in a CPU-only, network-disabled
worker. PATH must resolve Poppler pdftoppm and Python 3.10+ with DocReader's
RapidOCR 3.10, CPU onnxruntime and bundled PP-OCRv6 weights. The caller
enforces the 60-second job timeout. Empty or failed pages return nonzero.
"""
import json
import os
import re
import struct
import subprocess
import sys
from importlib.util import find_spec
from pathlib import Path


MAX_PDF = 100 * 1024 * 1024
MAX_OUTPUT = 1024 * 1024
EDGE = 2650
WEIGHTS = {"PP-OCRv6_det_small.onnx", "PP-OCRv6_rec_small.onnx", "ch_ppocr_mobile_v2.0_cls_mobile.onnx"}


def render(pdf, page):
    png = subprocess.run(
        ["pdftoppm", "-f", str(page), "-l", str(page), "-singlefile",
         "-scale-to", str(EDGE), "-gray", "-png", "-"],
        input=pdf, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=True, timeout=25,
    ).stdout
    if len(png) < 24 or not png.startswith(b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"):
        raise ValueError
    if not all(0 < side <= EDGE for side in struct.unpack(">II", png[16:24])):
        raise ValueError
    return png


def recognize(png):
    spec = find_spec("rapidocr")
    if not spec or not spec.origin:
        raise ImportError
    files = Path(spec.origin).parent.rglob("*.onnx")
    if not WEIGHTS.issubset(p.name for p in files if p.is_file() and p.stat().st_size):
        raise FileNotFoundError
    from rapidocr import RapidOCR

    engine = RapidOCR(params={
        "EngineConfig.onnxruntime.intra_op_num_threads": 2,
        "EngineConfig.onnxruntime.inter_op_num_threads": 1,
        "EngineConfig.onnxruntime.use_cuda": False,
    })
    return engine(png).txts


def request(args, stream):
    if len(args) != 1 or not re.fullmatch(r"[1-9][0-9]{0,3}|10000", args[0]):
        raise ValueError
    pdf = stream.read(MAX_PDF + 1)
    if len(pdf) > MAX_PDF or not pdf.startswith(b"%PDF-"):
        raise ValueError
    lines = recognize(render(pdf, int(args[0])))
    if lines is None:
        raise ValueError
    text = "\n".join(line.strip() for line in lines if line.strip())
    output = json.dumps({"text": text}, ensure_ascii=False).encode("utf-8")
    if not text or len(output) > MAX_OUTPUT:
        raise ValueError
    return output


def offline(event, _args):
    # Refuse Python-side weight retrieval even if a package version changes.
    if event in ("socket.getaddrinfo", "socket.connect", "urllib.Request"):
        raise PermissionError


def main():
    # Native libraries also write directly to the standard file descriptors.
    # Only the final JSON can reach the caller, never parser diagnostics.
    with os.fdopen(os.dup(1), "wb") as result, open(os.devnull, "wb") as sink:
        os.dup2(sink.fileno(), 1)
        os.dup2(sink.fileno(), 2)
        os.environ.update(CUDA_VISIBLE_DEVICES="", OMP_NUM_THREADS="2", OPENBLAS_NUM_THREADS="1")
        sys.addaudithook(offline)
        try:
            result.write(request(sys.argv[1:], sys.stdin.buffer))
        except Exception:
            return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
