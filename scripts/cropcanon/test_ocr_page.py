"""Run: python -IB -m unittest discover -s scripts/cropcanon -p test_ocr_page.py"""
import io
import json
import shutil
import struct
import subprocess
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

import ocr_page as ocr


def fixture_pdf():
    # Two blank pages with different aspect ratios, generated in memory.
    parts = [
        b"<< /Type /Catalog /Pages 2 0 R >>",
        b"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
        b"<< /Type /Page /Parent 2 0 R /Resources <<>> /MediaBox [0 0 200 400] >>",
        b"<< /Type /Page /Parent 2 0 R /Resources <<>> /MediaBox [0 0 400 200] >>",
    ]
    pdf = bytearray(b"%PDF-1.4\n")
    offsets = []
    for number, obj in enumerate(parts, 1):
        offsets.append(len(pdf))
        pdf += f"{number} 0 obj\n".encode() + obj + b"\nendobj\n"
    xref = len(pdf)
    pdf += b"xref\n0 5\n0000000000 65535 f \n"
    for pos in offsets:
        pdf += f"{pos:010d} 00000 n \n".encode()
    return bytes(pdf + f"trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n{xref}\n%%EOF\n".encode())


class PageTests(unittest.TestCase):
    def test_arguments_and_raw_input(self):
        for args in ([], ["0"], ["-1"], ["10001"], ["2", "file.pdf"], ["1.pdf"]):
            with self.assertRaises(ValueError):
                ocr.request(args, io.BytesIO(fixture_pdf()))
        with mock.patch.object(ocr, "MAX_PDF", 9):
            with self.assertRaises(ValueError):
                ocr.request(["1"], io.BytesIO(b"%PDF-12345"))
        with self.assertRaises(ValueError):
            ocr.request(["1"], io.BytesIO(b"not a PDF"))

    @unittest.skipUnless(shutil.which("pdftoppm"), "install Poppler to exercise rendering")
    def test_real_poppler_selects_only_second_page(self):
        png = ocr.render(fixture_pdf(), 2)
        self.assertEqual(struct.unpack(">II", png[16:24]), (2650, 1325))
        with self.assertRaises((ValueError, subprocess.CalledProcessError)):
            ocr.render(fixture_pdf(), 3)

    def test_oversized_render_is_rejected(self):
        png = b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR" + struct.pack(">II", 2651, 1)
        with mock.patch.object(ocr.subprocess, "run", return_value=SimpleNamespace(stdout=png)):
            with self.assertRaises(ValueError):
                ocr.render(fixture_pdf(), 1)

    def test_contract_and_empty_page(self):
        with mock.patch.object(ocr, "render", return_value=b"img") as render, \
                mock.patch.object(ocr, "recognize", return_value=["  甘蔗 ", " ", "ROC22"]) as read:
            output = ocr.request(["2"], io.BytesIO(fixture_pdf()))
            self.assertEqual(json.loads(output), {"text": "甘蔗\nROC22"})
            render.assert_called_once_with(fixture_pdf(), 2)
            read.assert_called_once_with(b"img")
            for empty in (None, [], ["  "]):
                read.return_value = empty
                with self.assertRaises(ValueError):
                    ocr.request(["2"], io.BytesIO(fixture_pdf()))
            read.return_value = ["中" * (1024 * 1024 // 3)]
            with self.assertRaises(ValueError):
                ocr.request(["1"], io.BytesIO(fixture_pdf()))

    def test_missing_weights_cannot_trigger_engine_download(self):
        with mock.patch.object(ocr, "find_spec", return_value=SimpleNamespace(origin=__file__)), \
                mock.patch.object(Path, "rglob", return_value=[]), \
                mock.patch.dict(sys.modules, {"rapidocr": mock.Mock()}) as modules:
            with self.assertRaises(FileNotFoundError):
                ocr.recognize(b"img")
            modules["rapidocr"].RapidOCR.assert_not_called()

    def test_cpu_configuration_and_offline_guard(self):
        module = mock.Mock()
        module.RapidOCR.return_value.return_value.txts = ["甘蔗"]
        weights = [mock.Mock(name="weight") for _ in ocr.WEIGHTS]
        for model, filename in zip(weights, ocr.WEIGHTS):
            model.name = filename
        with mock.patch.object(ocr, "find_spec", return_value=SimpleNamespace(origin=__file__)), \
                mock.patch.object(Path, "rglob", return_value=weights), \
                mock.patch.dict(sys.modules, {"rapidocr": module}):
            self.assertEqual(ocr.recognize(b"img"), ["甘蔗"])
            params = module.RapidOCR.call_args.kwargs["params"]
            self.assertFalse(params["EngineConfig.onnxruntime.use_cuda"])
            self.assertEqual(params["EngineConfig.onnxruntime.intra_op_num_threads"], 2)
        for event in ("socket.connect", "socket.getaddrinfo", "urllib.Request"):
            with self.assertRaises(PermissionError):
                ocr.offline(event, ())

    def test_invalid_pdf_process_hides_diagnostics(self):
        process = subprocess.run(
            [sys.executable, "-IB", str(Path(ocr.__file__)), "1"],
            input=b"%PDF-1.4\nprivate-title", capture_output=True, timeout=30,
        )
        self.assertNotEqual(process.returncode, 0)
        self.assertEqual(process.stdout + process.stderr, b"")
