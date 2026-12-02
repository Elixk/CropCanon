"""Unit tests for multi-format e-book pagination, PDF fast inspection, and RapidOCR routing."""

from __future__ import annotations

import base64
import io
import json
import os
import struct
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import zipfile

import numpy as np
from PIL import Image
from pypdf import PdfReader

from docreader import config as docreader_config
from docreader.parser import book_pages
from docreader.parser.book_pages import (
    BOOK_PAGES_FILE_TYPE,
    MAX_ATTACHED_IMAGES,
    MAX_BOOK_BYTES,
    parse_book_pages,
    split_into_pages,
)
from docreader.parser.parser import Parser
from docreader.parser.preflight import ERR_CNKI_CAJ_UNSUPPORTED, PreflightError


def _escape_pdf_literal(text: str) -> str:
    return text.replace("\\", "\\\\").replace("(", "\\(").replace(")", "\\)")


def _make_pdf_bytes(pages: list[dict]) -> bytes:
    """Build a valid multi-page PDF supporting text lines and DCTDecode JPEG boxes."""
    objects: list[bytes] = [
        b"<< /Type /Catalog /Pages 2 0 R >>",
        b"",  # /Pages placeholder
        b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
    ]
    page_obj_nums: list[int] = []

    for spec in pages:
        img_obj_num = None
        if spec.get("image_box"):
            img = Image.new("RGB", (240, 240), color=spec.get("image_color", (215, 228, 215)))
            buf = io.BytesIO()
            img.save(buf, format="JPEG", quality=85)
            jpeg_bytes = buf.getvalue()
            img_obj = (
                f"<< /Type /XObject /Subtype /Image /Width 240 /Height 240 "
                f"/ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode "
                f"/Length {len(jpeg_bytes)} >>\nstream\n"
            ).encode("ascii") + jpeg_bytes + b"\nendstream"
            objects.append(img_obj)
            img_obj_num = len(objects)

        ops: list[str] = []
        if spec.get("image_box") and img_obj_num is not None:
            x0, y0, x1, y1 = spec["image_box"]
            w_pt = x1 - x0
            h_pt = y1 - y0
            y_pdf = 842 - y1
            ops.append(f"q {w_pt} 0 0 {h_pt} {x0} {y_pdf} cm /Im0 Do Q")

        for line_idx, text in enumerate(spec.get("lines", [])):
            y = 762 - line_idx * 24
            ops.append(f"BT /F1 11 Tf 60 {y} Td ({_escape_pdf_literal(text)}) Tj ET")

        stream_bytes = "\n".join(ops).encode("latin-1", errors="replace")
        content_obj = (
            f"<< /Length {len(stream_bytes)} >>\nstream\n".encode("ascii")
            + stream_bytes
            + b"\nendstream"
        )
        objects.append(content_obj)
        content_obj_num = len(objects)

        xobj_part = f"/XObject << /Im0 {img_obj_num} 0 R >> " if img_obj_num is not None else ""
        page_obj = (
            f"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] "
            f"/Resources << /Font << /F1 3 0 R >> {xobj_part}>> "
            f"/Contents {content_obj_num} 0 R >>"
        ).encode("ascii")
        objects.append(page_obj)
        page_obj_nums.append(len(objects))

    kids = " ".join(f"{n} 0 R" for n in page_obj_nums)
    objects[1] = f"<< /Type /Pages /Count {len(page_obj_nums)} /Kids [{kids}] >>".encode("ascii")

    out = bytearray(b"%PDF-1.7\n")
    offsets: list[int] = []
    for idx, body in enumerate(objects, start=1):
        offsets.append(len(out))
        out += f"{idx} 0 obj\n".encode("ascii") + body + b"\nendobj\n"
    xref_pos = len(out)
    out += f"xref\n0 {len(objects) + 1}\n".encode("ascii")
    out += b"0000000000 65535 f \n"
    for off in offsets:
        out += f"{off:010d} 00000 n \n".encode("ascii")
    out += (
        f"trailer\n<< /Size {len(objects) + 1} /Root 1 0 R >>\n"
        f"startxref\n{xref_pos}\n%%EOF\n"
    ).encode("ascii")
    return bytes(out)


def _make_synthetic_epub(
    *,
    drm_encrypt_chapter: bool = False,
    font_obfuscation_only: bool = False,
) -> bytes:
    """Build a valid ZIP+OPF EPUB where spine order intentionally reverses manifest order."""
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as zf:
        zf.writestr("mimetype", "application/epub+zip", compress_type=zipfile.ZIP_STORED)
        zf.writestr(
            "META-INF/container.xml",
            '<?xml version="1.0"?>'
            '<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">'
            "<rootfiles>"
            '<rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>'
            "</rootfiles></container>",
        )
        zf.writestr(
            "OEBPS/content.opf",
            '<?xml version="1.0" encoding="utf-8"?>'
            '<package xmlns="http://www.idpf.org/2007/opf" version="3.0">'
            '<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">'
            "<dc:title>Sugarcane Cultivation</dc:title>"
            "<dc:language>zh</dc:language>"
            "</metadata>"
            "<manifest>"
            '<item id="ch2" href="ch2.xhtml" media-type="application/xhtml+xml"/>'
            '<item id="ch1" href="ch1.xhtml" media-type="application/xhtml+xml"/>'
            '<item id="notes" href="notes.xhtml" media-type="application/xhtml+xml"/>'
            "</manifest>"
            "<spine>"
            '<itemref idref="ch1"/>'
            '<itemref idref="ch2"/>'
            '<itemref idref="notes" linear="no"/>'
            "</spine>"
            "</package>",
        )
        zf.writestr(
            "OEBPS/ch1.xhtml",
            "<html><head><title>Ignored</title></head><body><h1>Chapter One</h1><p>First spine chapter content.</p></body></html>",
        )
        zf.writestr(
            "OEBPS/ch2.xhtml",
            "<html><body><h1>Chapter Two</h1><p>Second spine chapter content.</p></body></html>",
        )
        zf.writestr(
            "OEBPS/notes.xhtml",
            "<html><body><p>Non-linear footnote appendix.</p></body></html>",
        )
        if drm_encrypt_chapter:
            zf.writestr(
                "META-INF/encryption.xml",
                '<?xml version="1.0" encoding="UTF-8"?>'
                '<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container">'
                '<EncryptedData xmlns="http://www.w3.org/2001/04/xmlenc#">'
                '<EncryptionMethod Algorithm="http://www.w3.org/2001/04/xmlenc#aes128-cbc"/>'
                '<CipherData><CipherReference URI="OEBPS/ch1.xhtml"/></CipherData>'
                "</EncryptedData></encryption>",
            )
        elif font_obfuscation_only:
            zf.writestr("OEBPS/fonts/body.woff2", b"fontdata")
            zf.writestr(
                "META-INF/encryption.xml",
                '<?xml version="1.0" encoding="UTF-8"?>'
                '<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container">'
                '<EncryptedData xmlns="http://www.w3.org/2001/04/xmlenc#">'
                '<EncryptionMethod Algorithm="http://www.idpf.org/2008/embedding"/>'
                '<CipherData><CipherReference URI="OEBPS/fonts/body.woff2"/></CipherData>'
                "</EncryptedData></encryption>",
            )
    return buf.getvalue()


def _make_synthetic_docx_zip() -> bytes:
    """Build a minimal valid OOXML .docx archive containing paragraphs and a table."""
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as zf:
        zf.writestr(
            "[Content_Types].xml",
            '<?xml version="1.0" encoding="UTF-8"?>'
            '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
            '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
            '<Default Extension="xml" ContentType="application/xml"/>'
            '<Override PartName="/word/document.xml" '
            'ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>'
            "</Types>",
        )
        zf.writestr(
            "_rels/.rels",
            '<?xml version="1.0" encoding="UTF-8"?>'
            '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
            '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>'
            "</Relationships>",
        )
        zf.writestr(
            "word/document.xml",
            '<?xml version="1.0" encoding="UTF-8"?>'
            '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
            "<w:body>"
            "<w:p><w:r><w:t>First paragraph on sugarcane irrigation.</w:t></w:r></w:p>"
            "<w:tbl><w:tr>"
            "<w:tc><w:p><w:r><w:t>Cultivar</w:t></w:r></w:p></w:tc>"
            "<w:tc><w:p><w:r><w:t>Brix</w:t></w:r></w:p></w:tc>"
            "</w:tr><w:tr>"
            "<w:tc><w:p><w:r><w:t>ROC22</w:t></w:r></w:p></w:tc>"
            "<w:tc><w:p><w:r><w:t>14.8%</w:t></w:r></w:p></w:tc>"
            "</w:tr></w:tbl>"
            "<w:p><w:r><w:t>Closing agronomic paragraph.</w:t></w:r></w:p>"
            "</w:body></w:document>",
        )
    return buf.getvalue()


class SplitIntoPagesTest(unittest.TestCase):
    def test_deterministic_cjk_and_latin_pagination_and_sentence_splitting(self):
        long_cjk = "甘蔗高产栽培需要合理水肥调控。" * 10 + "宿根蔗管理决定连续收获产量！" + "土壤有机质提升改善根系活力？"
        long_latin = (
            " ".join(["Sugarcane cultivar ROC22 responds strongly to drip fertigation."] * 8)
            + " Yield stability matters! Nitrogen efficiency improves?"
        )
        text = f"Paragraph one.\n\n{long_cjk}\n\n{long_latin}\n\nFinal short note."

        pages_a = split_into_pages(text, page_chars=120)
        pages_b = split_into_pages(text, page_chars=120)

        self.assertEqual(pages_a, pages_b)
        self.assertGreater(len(pages_a), 3)
        for p in pages_a:
            self.assertLessEqual(len(p), 120)
        joined = "\n".join(pages_a)
        self.assertIn("Sugarcane", joined)
        self.assertIn("甘蔗高产栽培", joined)
        self.assertIn("Final short note.", pages_a[-1])

    def test_oversized_sentence_splits_at_word_boundary_never_mid_word(self):
        words = [f"word{idx:03d}" for idx in range(60)]
        text = " ".join(words)
        pages = split_into_pages(text, page_chars=50)
        self.assertGreater(len(pages), 1)
        for page in pages:
            self.assertLessEqual(len(page), 50)
            for token in page.split():
                self.assertIn(token, words)


class ReflowableEBookTest(unittest.TestCase):
    def test_epub_spine_order_and_drm_rejection_and_font_obfuscation(self):
        epub_bytes = _make_synthetic_epub()
        doc = parse_book_pages(
            epub_bytes,
            file_name="manual.epub",
            overrides={"start_page": "1", "max_pages": "10"},
        )
        payload = json.loads(doc.content)
        self.assertEqual(payload["source_format"], "epub")
        self.assertEqual(payload["inspector_engine"], "reflowable")
        self.assertEqual(payload["ocr_engine"], "none")
        self.assertEqual(payload["total_pages"], 1)
        page_text = payload["pages"][0]["text"]
        self.assertLess(page_text.index("Chapter One"), page_text.index("Chapter Two"))
        self.assertNotIn("Non-linear footnote appendix", page_text)
        self.assertEqual(payload["pages"][0]["route"], "reflowable")
        self.assertEqual(payload["stats"]["native_text_pages"], 1)

        # Font obfuscation must remain readable
        obf_doc = parse_book_pages(_make_synthetic_epub(font_obfuscation_only=True), file_name="obf.epub")
        self.assertIn("Chapter One", json.loads(obf_doc.content)["pages"][0]["text"])

        # DRM-protected chapter must be rejected cleanly
        with self.assertRaises(ValueError) as ctx:
            parse_book_pages(_make_synthetic_epub(drm_encrypt_chapter=True), file_name="drm.epub")
        self.assertIn("DRM", str(ctx.exception))

    def test_docx_paragraphs_and_tables_and_xml_fallback(self):
        docx_bytes = _make_synthetic_docx_zip()
        doc = parse_book_pages(docx_bytes, file_name="handbook.docx")
        payload = json.loads(doc.content)
        self.assertEqual(payload["source_format"], "docx")
        body = payload["pages"][0]["text"]
        self.assertIn("First paragraph on sugarcane irrigation.", body)
        self.assertIn("ROC22 | 14.8%", body)
        self.assertIn("Closing agronomic paragraph.", body)

        # Simulate python-docx missing/failing -> stdlib XML fallback still reads paragraphs + tables
        with patch.dict("sys.modules", {"docx": None}):
            fallback_doc = parse_book_pages(docx_bytes, file_name="handbook.docx")
        fallback_body = json.loads(fallback_doc.content)["pages"][0]["text"]
        self.assertIn("ROC22 | 14.8%", fallback_body)
        self.assertIn("Closing agronomic paragraph.", fallback_body)

    def test_markdown_and_txt_bom_crlf_and_window_slicing(self):
        para = "Crop canopy interception rises with leaf area index. " * 25
        raw_text = "\ufeff" + "\r\n\r\n".join(f"Section {i}: {para}" for i in range(1, 8))
        doc = parse_book_pages(
            raw_text.encode("utf-8"),
            file_name="notes.markdown",
            overrides={"start_page": "2", "max_pages": "2"},
        )
        payload = json.loads(doc.content)
        self.assertEqual(payload["source_format"], "md")
        self.assertGreater(payload["total_pages"], 3)
        self.assertEqual(payload["start_page"], 2)
        self.assertEqual(payload["end_page"], 3)
        self.assertEqual(len(payload["pages"]), 2)
        self.assertEqual([p["page_number"] for p in payload["pages"]], [2, 3])


class ValidationAndRejectionTest(unittest.TestCase):
    def test_caj_and_legacy_ebook_rejections(self):
        with self.assertRaises(PreflightError) as caj_ctx:
            parse_book_pages(b"CAJ\x00binary-cnki-payload", file_name="paper.caj")
        self.assertEqual(caj_ctx.exception.code, ERR_CNKI_CAJ_UNSUPPORTED)

        with self.assertRaises(PreflightError) as kdh_ctx:
            parse_book_pages(b"any-bytes", file_name="thesis.kdh")
        self.assertEqual(kdh_ctx.exception.code, ERR_CNKI_CAJ_UNSUPPORTED)

        for ext, hint in (
            ("book.mobi", "EPUB"),
            ("book.azw3", "EPUB"),
            ("legacy.doc", ".docx"),
        ):
            with self.subTest(ext=ext):
                with self.assertRaises(ValueError) as exc_ctx:
                    parse_book_pages(b"dummy-payload", file_name=ext)
                self.assertIn(hint, str(exc_ctx.exception))

        # Legacy OLE Word file renamed to .docx
        with self.assertRaises(ValueError) as ole_ctx:
            parse_book_pages(b"\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1legacy", file_name="renamed.docx")
        self.assertIn(".docx", str(ole_ctx.exception))

    def test_max_book_bytes_and_max_pages_cap(self):
        oversized = b"x" * (MAX_BOOK_BYTES + 1)
        with self.assertRaises(ValueError) as size_ctx:
            parse_book_pages(oversized, file_name="huge.txt")
        self.assertIn("64 MiB", str(size_ctx.exception))

        # max_pages="0" caps safely at 1000 pages per call
        big_text = "\n\n".join(f"Paragraph {i:04d} " + ("x" * 2380) for i in range(1050))
        doc = parse_book_pages(
            big_text.encode("utf-8"),
            file_name="big.txt",
            overrides={"start_page": "1", "max_pages": "0"},
        )
        payload = json.loads(doc.content)
        self.assertGreater(payload["total_pages"], 1000)
        self.assertEqual(payload["end_page"], 1000)
        self.assertEqual(len(payload["pages"]), 1000)


class PDFInspectionAndOCRTest(unittest.TestCase):
    def _hybrid_4page_pdf(self) -> bytes:
        return _make_pdf_bytes(
            [
                {"lines": ["Page 1 clean agronomic text on sugarcane sucrose accumulation."]},
                {"image_box": (20, 20, 575, 820), "lines": []},
                {"lines": ["Page 3 clean text with nitrogen fertilization trial details."]},
                {"lines": ["Page 4 clean concluding remarks on ratoon management."]},
            ]
        )

    def test_pdf_pagination_and_subset_slice_with_pypdfium_fallback(self):
        pdf_bytes = self._hybrid_4page_pdf()
        doc = parse_book_pages(
            pdf_bytes,
            file_name="monograph.pdf",
            overrides={
                "source_format": "pdf",
                "ocr_mode": "off",
                "start_page": "2",
                "max_pages": "2",
                "return_pdf_subset": "true",
                "subset_pages": "1,3",
            },
        )
        payload = json.loads(doc.content)
        self.assertEqual(payload["total_pages"], 4)
        self.assertEqual(payload["start_page"], 2)
        self.assertEqual(payload["end_page"], 3)
        self.assertEqual(payload["inspector_engine"], "pypdfium2")
        self.assertEqual(payload["ocr_engine"], "none")
        self.assertEqual(payload["pages"][0]["route"], "empty_skipped")
        self.assertEqual(payload["pages"][1]["route"], "native_text")
        self.assertIn("nitrogen fertilization", payload["pages"][1]["text"])
        self.assertIn("subset.pdf", doc.images)

        subset_bytes = base64.b64decode(doc.images["subset.pdf"])
        reader = PdfReader(io.BytesIO(subset_bytes))
        self.assertEqual(len(reader.pages), 2)
        self.assertIn("Page 1 clean", reader.pages[0].extract_text())
        self.assertIn("Page 3 clean", reader.pages[1].extract_text())

        # Without subset_pages, return_pdf_subset slices [start_page..end_page]
        doc_window = parse_book_pages(
            pdf_bytes,
            file_name="monograph.pdf",
            overrides={
                "ocr_mode": "off",
                "start_page": "3",
                "max_pages": "2",
                "return_pdf_subset": "true",
            },
        )
        window_reader = PdfReader(io.BytesIO(base64.b64decode(doc_window.images["subset.pdf"])))
        self.assertEqual(len(window_reader.pages), 2)
        self.assertIn("Page 3 clean", window_reader.pages[0].extract_text())
        self.assertIn("Page 4 clean", window_reader.pages[1].extract_text())

    def test_pdf_inspector_fast_path_and_pua_garbled_forcing_needs_ocr(self):
        pdf_bytes = _make_pdf_bytes(
            [
                {"lines": ["Page 1 clean text."]},
                {"lines": ["Page 2 garbled placeholder."]},
                {"image_box": (20, 20, 575, 820), "lines": []},
            ]
        )

        class FakeInspector:
            @staticmethod
            def detect_pdf_bytes(_data: bytes):
                return SimpleNamespace(
                    page_count=3,
                    pages_needing_ocr=[3],
                    ocr_reasons_by_page=[SimpleNamespace(page=3, reasons=["image_only"])],
                )

            @staticmethod
            def extract_pages_markdown_bytes(_data: bytes, pages=None):
                assert pages == [0, 1]  # 0-indexed native candidates
                return SimpleNamespace(
                    pages_needing_ocr=[3],
                    pages=[
                        SimpleNamespace(page=0, markdown="# Chapter 1\n\nMulti-column clean markdown.", needs_ocr=False),
                        # PUA characters must trigger scan_text_quality / analyze_pua_text -> needs_ocr!
                        SimpleNamespace(page=1, markdown="Corrupted \ue010\ue011\ue012 font glyphs.", needs_ocr=False),
                    ],
                )

        def fake_ocr(_img_bytes: bytes):
            return "Recovered local RapidOCR text with high confidence and enough length.", 0.91

        with patch.object(book_pages, "_get_pdf_inspector_module", return_value=FakeInspector):
            doc = parse_book_pages(
                pdf_bytes,
                file_name="fast.pdf",
                overrides={"ocr_mode": "auto", "return_images_for": "escalated"},
                ocr_runner=fake_ocr,
            )

        payload = json.loads(doc.content)
        self.assertEqual(payload["inspector_engine"], "pdf_inspector")
        self.assertEqual(payload["ocr_engine"], "rapidocr_ppocr")
        self.assertEqual(payload["pages"][0]["route"], "native_text")
        self.assertIn("Multi-column clean markdown", payload["pages"][0]["text"])
        # Page 2 had PUA text -> forced to needs_ocr -> recovered by fake_ocr
        self.assertEqual(payload["pages"][1]["route"], "local_ocr")
        self.assertFalse(payload["pages"][1]["needs_hosted_escalation"])
        # Page 3 was image_only -> recovered by fake_ocr
        self.assertEqual(payload["pages"][2]["route"], "local_ocr")
        self.assertEqual(doc.images, {})

    def test_rapidocr_escalation_and_mineru_vision_paddleocr_modes(self):
        pdf_bytes = _make_pdf_bytes(
            [
                {"lines": ["Page 1 native digital text about sugarcane cultivars."]},
                {"image_box": (20, 20, 575, 820), "lines": []},
            ]
        )

        # Low-confidence RapidOCR (<0.72) triggers escalation + JPEG attachment
        doc_low = parse_book_pages(
            pdf_bytes,
            file_name="lowconf.pdf",
            overrides={"ocr_mode": "auto", "return_images_for": "escalated"},
            ocr_runner=lambda _b: ("noisy text", 0.55),
        )
        p_low = json.loads(doc_low.content)
        self.assertEqual(p_low["pages"][1]["route"], "local_ocr_escalated")
        self.assertTrue(p_low["pages"][1]["needs_hosted_escalation"])
        self.assertEqual(p_low["pages"][1]["text"], "noisy text")
        self.assertEqual(p_low["pages"][1]["image_key"], "book_page_2.jpg")
        self.assertIn("book_page_2.jpg", doc_low.images)
        self.assertEqual(p_low["stats"]["escalated_pages"], 1)

        # Short text (<30 chars) on image-heavy page triggers escalation even at high confidence
        doc_short = parse_book_pages(
            pdf_bytes,
            file_name="shortimg.pdf",
            overrides={"ocr_mode": "auto", "return_images_for": "escalated"},
            ocr_runner=lambda _b: ("Fig 1", 0.95),
        )
        p_short = json.loads(doc_short.content)
        self.assertTrue(p_short["pages"][1]["needs_hosted_escalation"])
        self.assertEqual(p_short["pages"][1]["route"], "local_ocr_escalated")

        # rapidocr mode keeps local_ocr without escalation even on low confidence
        doc_rapid = parse_book_pages(
            pdf_bytes,
            file_name="rapid.pdf",
            overrides={"ocr_mode": "rapidocr"},
            ocr_runner=lambda _b: ("ok local", 0.50),
        )
        p_rapid = json.loads(doc_rapid.content)
        self.assertEqual(p_rapid["pages"][1]["route"], "local_ocr")
        self.assertFalse(p_rapid["pages"][1]["needs_hosted_escalation"])

        # paddleocr mode with return_images_for="escalated" emits pending_paddleocr + JPEG + fallback text
        doc_paddle = parse_book_pages(
            pdf_bytes,
            file_name="paddle.pdf",
            overrides={"ocr_mode": "paddleocr", "return_images_for": "escalated"},
            ocr_runner=lambda _b: ("Paddle local fallback text.", 0.90),
        )
        p_paddle = json.loads(doc_paddle.content)
        self.assertEqual(p_paddle["pages"][1]["route"], "pending_paddleocr")
        self.assertTrue(p_paddle["pages"][1]["needs_hosted_escalation"])
        self.assertEqual(p_paddle["pages"][1]["text"], "Paddle local fallback text.")
        self.assertIn("book_page_2.jpg", doc_paddle.images)

        # mineru mode skips RapidOCR completely
        called = {"ocr": 0}

        def fail_if_called(_b: bytes):
            called["ocr"] += 1
            return "", 0.0

        doc_mineru = parse_book_pages(
            pdf_bytes,
            file_name="mineru.pdf",
            overrides={"ocr_mode": "mineru"},
            ocr_runner=fail_if_called,
        )
        self.assertEqual(called["ocr"], 0)
        p_mineru = json.loads(doc_mineru.content)
        self.assertEqual(p_mineru["pages"][1]["route"], "pending_mineru")
        self.assertTrue(p_mineru["pages"][1]["needs_hosted_escalation"])

        # vision mode with vision_all attaches ALL pages and skips OCR
        doc_vision = parse_book_pages(
            pdf_bytes,
            file_name="vision.pdf",
            overrides={"ocr_mode": "vision", "return_images_for": "vision_all"},
            ocr_runner=fail_if_called,
        )
        self.assertEqual(called["ocr"], 0)
        p_vision = json.loads(doc_vision.content)
        self.assertEqual(p_vision["ocr_engine"], "pending_vlm")
        self.assertEqual([p["route"] for p in p_vision["pages"]], ["pending_vlm", "pending_vlm"])
        self.assertEqual(sorted(doc_vision.images.keys()), ["book_page_1.jpg", "book_page_2.jpg"])

    def test_image_attachment_cap_at_24_images(self):
        pages = [{"image_box": (20, 20, 575, 820), "lines": []} for _ in range(28)]
        pdf_bytes = _make_pdf_bytes(pages)
        doc = parse_book_pages(
            pdf_bytes,
            file_name="many_scans.pdf",
            overrides={"ocr_mode": "vision", "return_images_for": "vision_all"},
        )
        payload = json.loads(doc.content)
        self.assertEqual(len(payload["pages"]), 28)
        self.assertEqual(len(doc.images), MAX_ATTACHED_IMAGES)
        attached_pages = [p for p in payload["pages"] if p["image_key"]]
        self.assertEqual(len(attached_pages), MAX_ATTACHED_IMAGES)

    def test_parser_facade_routes_book_pages_before_preflight_and_magic_overwrite(self):
        parser = Parser()
        # Small 1-page PDF (<50KB) would trigger ERR_PDF_SUSPECT_COVER_OR_EMPTY if
        # _preflight_before_dispatch ran; cropcanon-book-pages bypasses it cleanly.
        pdf_bytes = _make_pdf_bytes([{"lines": ["Single page leaflet."]}])

        doc = parser.parse_file(
            "leaflet.pdf",
            BOOK_PAGES_FILE_TYPE,
            pdf_bytes,
            engine_overrides={"ocr_mode": "off"},
        )
        self.assertEqual(doc.metadata["cropcanon_book_pages"], "true")
        self.assertEqual(json.loads(doc.content)["pages"][0]["text"], "Single page leaflet.")

        stream = parser.parse_file_stream(
            "leaflet.pdf",
            BOOK_PAGES_FILE_TYPE,
            pdf_bytes,
            engine_overrides={"ocr_mode": "vision", "return_images_for": "vision_all"},
        )
        self.assertEqual(stream.image_count, 1)
        self.assertIn("book_page_1.jpg", stream.document.images)

        # Plain text via Parser facade must NOT be overwritten by detect_effective_file_type
        md_doc = parser.parse_file(
            "guide.md",
            BOOK_PAGES_FILE_TYPE,
            b"# Agronomic Guide\n\nApply potash at tillering.",
        )
        self.assertEqual(json.loads(md_doc.content)["source_format"], "md")

    def test_pdf_inspector_process_fallback_and_exception_fallback_to_pypdfium(self):
        pdf_bytes = _make_pdf_bytes(
            [
                {"lines": ["Page 1 clean text."]},
                {"image_box": (20, 20, 575, 820), "lines": []},
            ]
        )

        class LegacyProcessOnlyInspector:
            @staticmethod
            def detect_pdf_bytes(_data: bytes):
                return SimpleNamespace(page_count=2, pages_needing_ocr=[2], ocr_reasons_by_page=[])

            @staticmethod
            def process_pdf_bytes(_data: bytes, pages=None):
                assert pages == [1]
                return SimpleNamespace(
                    markdown="Extracted via process_pdf_bytes.",
                    has_encoding_issues=False,
                    pages_needing_ocr=[],
                )

        with patch.object(book_pages, "_get_pdf_inspector_module", return_value=LegacyProcessOnlyInspector):
            doc = parse_book_pages(
                pdf_bytes,
                file_name="legacy_api.pdf",
                overrides={"ocr_mode": "off"},
            )
        payload = json.loads(doc.content)
        self.assertEqual(payload["inspector_engine"], "pdf_inspector")
        self.assertEqual(payload["pages"][0]["text"], "Extracted via process_pdf_bytes.")
        self.assertEqual(payload["pages"][1]["route"], "empty_skipped")

        class BrokenInspector:
            @staticmethod
            def detect_pdf_bytes(_data: bytes):
                raise RuntimeError("rust binding panic")

        with patch.object(book_pages, "_get_pdf_inspector_module", return_value=BrokenInspector):
            doc_fb = parse_book_pages(
                pdf_bytes,
                file_name="fallback.pdf",
                overrides={"ocr_mode": "off"},
            )
        payload_fb = json.loads(doc_fb.content)
        self.assertEqual(payload_fb["inspector_engine"], "pypdfium2")
        self.assertIn("Page 1 clean text", payload_fb["pages"][0]["text"])

    def test_rapidocr_wrapper_and_auto_fallback_and_image_policies(self):
        pdf_bytes = _make_pdf_bytes(
            [
                {"lines": ["Page 1 native digital text about sugarcane cultivars."]},
                {"image_box": (20, 20, 575, 820), "lines": []},
            ]
        )

        # Fake RapidOCR class exercises _default_rapidocr_runner + _parse_rapidocr_output
        calls = {"init": 0, "use_cls": []}

        class FakeRapidOCR:
            def __init__(self, params=None):
                calls["init"] += 1

            def __call__(self, _img, use_cls=False):
                calls["use_cls"].append(use_cls)
                return SimpleNamespace(
                    txts=["First recognized line of agronomic data.", "Second recognized line of yield metrics."],
                    scores=[0.92, 0.88],
                )

        fake_rapidocr_mod = SimpleNamespace(RapidOCR=FakeRapidOCR)
        # Clear thread-local cached engine before and after test
        if hasattr(book_pages._rapidocr_local, "engine"):
            delattr(book_pages._rapidocr_local, "engine")
        try:
            with patch.dict("sys.modules", {"rapidocr": fake_rapidocr_mod}):
                doc_real_wrapper = parse_book_pages(
                    pdf_bytes,
                    file_name="wrapper.pdf",
                    overrides={"ocr_mode": "auto"},
                )
        finally:
            if hasattr(book_pages._rapidocr_local, "engine"):
                delattr(book_pages._rapidocr_local, "engine")

        self.assertEqual(calls["init"], 1)
        self.assertEqual(calls["use_cls"], [True])
        p_wrap = json.loads(doc_real_wrapper.content)
        self.assertEqual(p_wrap["pages"][1]["route"], "local_ocr")
        self.assertAlmostEqual(p_wrap["pages"][1]["confidence"], 0.9, places=3)
        self.assertFalse(p_wrap["pages"][1]["needs_hosted_escalation"])

        # Garbled / empty OCR output escalates in auto mode
        for bad_ocr in (("", 0.0), ("Bad \ue010\ue011\ue012 output with enough length to pass char check", 0.95)):
            doc_bad = parse_book_pages(
                pdf_bytes,
                file_name="badocr.pdf",
                overrides={"ocr_mode": "auto", "return_images_for": "escalated"},
                ocr_runner=lambda _b, res=bad_ocr: res,
            )
            p_bad = json.loads(doc_bad.content)
            self.assertTrue(p_bad["pages"][1]["needs_hosted_escalation"])
            self.assertEqual(p_bad["pages"][1]["route"], "local_ocr_escalated")
            self.assertIn("book_page_2.jpg", doc_bad.images)

        # Missing rapidocr module escalates gracefully in auto mode, raises in rapidocr mode
        with patch.dict("sys.modules", {"rapidocr": None}):
            if hasattr(book_pages._rapidocr_local, "engine"):
                delattr(book_pages._rapidocr_local, "engine")
            doc_missing = parse_book_pages(
                pdf_bytes,
                file_name="missing_ocr.pdf",
                overrides={"ocr_mode": "auto", "return_images_for": "escalated"},
            )
            p_missing = json.loads(doc_missing.content)
            self.assertEqual(p_missing["ocr_engine"], "rapidocr_unavailable")
            self.assertTrue(p_missing["pages"][1]["needs_hosted_escalation"])
            self.assertIn("book_page_2.jpg", doc_missing.images)

            with self.assertRaises(RuntimeError):
                parse_book_pages(
                    pdf_bytes,
                    file_name="missing_ocr.pdf",
                    overrides={"ocr_mode": "rapidocr"},
                )

        # ocr_mode="vision" with default return_images_for="none" still attaches scanned page JPEGs only
        doc_vis_def = parse_book_pages(
            pdf_bytes,
            file_name="vis_def.pdf",
            overrides={"ocr_mode": "vision"},
        )
        p_vis_def = json.loads(doc_vis_def.content)
        self.assertEqual(p_vis_def["pages"][0]["route"], "native_text")
        self.assertEqual(p_vis_def["pages"][0]["image_key"], "")
        self.assertEqual(p_vis_def["pages"][1]["route"], "pending_vlm")
        self.assertEqual(p_vis_def["pages"][1]["image_key"], "book_page_2.jpg")
        self.assertEqual(list(doc_vis_def.images.keys()), ["book_page_2.jpg"])

        # return_images_for="scanned" attaches scanned page even when local RapidOCR succeeded
        doc_scanned = parse_book_pages(
            pdf_bytes,
            file_name="scanned_attach.pdf",
            overrides={"ocr_mode": "rapidocr", "return_images_for": "scanned"},
            ocr_runner=lambda _b: ("Clean local OCR text exceeding thirty chars easily.", 0.92),
        )
        self.assertEqual(list(doc_scanned.images.keys()), ["book_page_2.jpg"])

    def test_invalid_overrides_and_out_of_range_bounds(self):
        pdf_bytes = _make_pdf_bytes([{"lines": ["Only one page."]}])
        for bad_overrides in (
            {"start_page": "0"},
            {"start_page": "2"},
            {"max_pages": "-1"},
            {"ocr_mode": "unknown"},
            {"return_images_for": "all"},
            {"return_pdf_subset": "true", "subset_pages": "1,9"},
        ):
            with self.subTest(overrides=bad_overrides):
                with self.assertRaises(ValueError):
                    parse_book_pages(pdf_bytes, file_name="one.pdf", overrides=bad_overrides)


def _forge_zip_entry_declared_size(raw_zip: bytes, entry_name: str, fake_size: int) -> bytes:
    """Rewrite both local and central directory uncompressed size fields for ``entry_name``."""
    data = bytearray(raw_zip)
    with zipfile.ZipFile(io.BytesIO(raw_zip), "r") as zf:
        info = zf.getinfo(entry_name)
        real_bytes = struct.pack("<I", info.file_size)
        fake_bytes = struct.pack("<I", fake_size)
        local_pos = info.header_offset + 22
        assert data[local_pos : local_pos + 4] == real_bytes
        data[local_pos : local_pos + 4] = fake_bytes

        name_bytes = entry_name.encode("utf-8")
        cd_pos = bytes(data).find(b"PK\x01\x02", info.header_offset)
        while cd_pos != -1:
            name_len = struct.unpack("<H", data[cd_pos + 28 : cd_pos + 30])[0]
            if data[cd_pos + 46 : cd_pos + 46 + name_len] == name_bytes:
                assert data[cd_pos + 24 : cd_pos + 28] == real_bytes
                data[cd_pos + 24 : cd_pos + 28] = fake_bytes
                break
            cd_pos = bytes(data).find(b"PK\x01\x02", cd_pos + 4)
    return bytes(data)


class ZipBombAndGrpcConfigTest(unittest.TestCase):
    def test_epub_and_docx_reject_oversized_entries_too_many_entries_and_forged_headers(self):
        # 1. Too many entries (> MAX_ZIP_ENTRIES)
        many_buf = io.BytesIO()
        with zipfile.ZipFile(many_buf, "w", compression=zipfile.ZIP_DEFLATED) as zf:
            for idx in range(12):
                zf.writestr(f"OEBPS/p{idx}.xhtml", "<p>hi</p>")
        with patch.object(book_pages, "MAX_ZIP_ENTRIES", 10):
            with self.assertRaises(ValueError) as ctx_many:
                parse_book_pages(many_buf.getvalue(), file_name="many.epub")
            self.assertIn("exceeds safe uncompressed ZIP limit", str(ctx_many.exception))

        # 2. Declared per-entry size > MAX_ZIP_ENTRY_UNCOMPRESSED_BYTES (high compression ratio)
        bomb_payload = b"\x00" * (200 * 1024)
        docx_bomb = io.BytesIO()
        with zipfile.ZipFile(docx_bomb, "w", compression=zipfile.ZIP_DEFLATED) as zf:
            zf.writestr("word/document.xml", bomb_payload)
        with patch.object(book_pages, "MAX_ZIP_ENTRY_UNCOMPRESSED_BYTES", 100 * 1024):
            with self.assertRaises(ValueError) as ctx_entry:
                parse_book_pages(docx_bomb.getvalue(), file_name="bomb.docx")
            self.assertIn("exceeds safe uncompressed ZIP limit", str(ctx_entry.exception))

        # 3. Cumulative declared uncompressed size > MAX_ZIP_TOTAL_UNCOMPRESSED_BYTES across entries
        multi_epub = io.BytesIO()
        with zipfile.ZipFile(multi_epub, "w", compression=zipfile.ZIP_DEFLATED) as zf:
            zf.writestr("OEBPS/ch1.xhtml", "<p>" + ("a" * 60_000) + "</p>")
            zf.writestr("OEBPS/ch2.xhtml", "<p>" + ("b" * 60_000) + "</p>")
        with patch.object(book_pages, "MAX_ZIP_TOTAL_UNCOMPRESSED_BYTES", 80_000):
            with self.assertRaises(ValueError) as ctx_total:
                parse_book_pages(multi_epub.getvalue(), file_name="cumul.epub")
            self.assertIn("exceeds safe uncompressed ZIP limit", str(ctx_total.exception))

        # 4. Byte-level forged ZipInfo.file_size header (claims 16 bytes on 200 KiB deflate stream)
        forged_epub = _forge_zip_entry_declared_size(
            _make_forged_epub_bytes(bomb_payload), "OEBPS/bomb.bin", 16
        )
        with zipfile.ZipFile(io.BytesIO(forged_epub), "r") as check_zf:
            self.assertEqual(check_zf.getinfo("OEBPS/bomb.bin").file_size, 16)

        with patch.object(book_pages, "MAX_ZIP_ENTRY_UNCOMPRESSED_BYTES", 100 * 1024):
            with self.assertRaises(ValueError):
                parse_book_pages(forged_epub, file_name="forged.epub")

        # 5. Stream-level forged size guard: declared file_size=16 passes header check,
        # while actual stream emits >100 KiB -> both _preflight_zip_archive and
        # _read_zip_entry_bounded must abort with "exceeds safe uncompressed ZIP limit".
        class _ForgedStreamZip:
            def __init__(self, payload: bytes):
                self._payload = payload
                self._info = zipfile.ZipInfo("word/document.xml")
                self._info.file_size = 16

            def infolist(self):
                return [self._info]

            def open(self, *_args, **_kwargs):
                return io.BytesIO(self._payload)

        fake_zf = _ForgedStreamZip(bomb_payload)
        with patch.object(book_pages, "MAX_ZIP_ENTRY_UNCOMPRESSED_BYTES", 100 * 1024):
            with self.assertRaises(ValueError) as ctx_stream_preflight:
                book_pages._preflight_zip_archive(fake_zf, "forged_stream.docx", "book.docx")  # type: ignore[arg-type]
            self.assertIn("exceeds safe uncompressed ZIP limit", str(ctx_stream_preflight.exception))

            with self.assertRaises(ValueError) as ctx_bounded:
                book_pages._read_zip_entry_bounded(
                    fake_zf,  # type: ignore[arg-type]
                    "word/document.xml",
                    [0],
                    "forged_stream.docx",
                    max_entry_bytes=100 * 1024,
                    max_total_bytes=200 * 1024,
                )
            self.assertIn("exceeds safe uncompressed ZIP limit", str(ctx_bounded.exception))

        # 6. Archives between SAFE_DOM_PARSER_MAX_UNCOMPRESSED_BYTES and MAX_ZIP_TOTAL_UNCOMPRESSED_BYTES
        # bypass ebooklib/python-docx and parse via bounded ZIP reader directly.
        with patch.object(book_pages, "SAFE_DOM_PARSER_MAX_UNCOMPRESSED_BYTES", 100), patch(
            "ebooklib.epub.read_epub", side_effect=AssertionError("ebooklib should be skipped")
        ), patch(
            "docx.Document", side_effect=AssertionError("python-docx should be skipped")
        ):
            epub_doc = parse_book_pages(_make_synthetic_epub(), file_name="bounded.epub")
            self.assertIn("First spine chapter content.", json.loads(epub_doc.content)["pages"][0]["text"])
            docx_doc = parse_book_pages(_make_synthetic_docx_zip(), file_name="bounded.docx")
            self.assertIn("ROC22 | 14.8%", json.loads(docx_doc.content)["pages"][0]["text"])

    def test_rapidocr_output_handles_numpy_ndarray_scores_and_txts(self):
        res = SimpleNamespace(
            txts=np.array(["Sugarcane sucrose content 14.8%", "Guangxi trial plot"]),
            scores=np.array([0.94, 0.86], dtype=np.float32),
        )
        text, conf = book_pages._parse_rapidocr_output(res)
        self.assertIn("Sugarcane sucrose content 14.8%", text)
        self.assertAlmostEqual(conf, 0.9, places=4)

    def test_config_grpc_max_message_bytes_floor_and_main_wiring(self):
        with patch.dict(os.environ, {}, clear=True):
            cfg = docreader_config.load_config()
        # Preserve upstream 50 MiB default on grpc_max_file_size_mb while enforcing >= 68 MiB floor
        self.assertEqual(cfg.grpc_max_file_size_mb, 50 * 1024 * 1024)
        self.assertEqual(cfg.grpc_max_message_bytes, 68 * 1024 * 1024)

        with patch.dict(os.environ, {"DOCREADER_GRPC_MAX_FILE_SIZE_MB": "200"}, clear=True):
            cfg_large = docreader_config.load_config()
        self.assertEqual(cfg_large.grpc_max_file_size_mb, 200 * 1024 * 1024)
        self.assertEqual(cfg_large.grpc_max_message_bytes, 200 * 1024 * 1024)


def _make_forged_epub_bytes(bomb_payload: bytes) -> bytes:
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        zf.writestr("mimetype", "application/epub+zip", compress_type=zipfile.ZIP_STORED)
        zf.writestr("OEBPS/ch1.xhtml", "<html><body><p>Valid text.</p></body></html>")
        zf.writestr("OEBPS/bomb.bin", bomb_payload)
    return buf.getvalue()


if __name__ == "__main__":
    unittest.main()
