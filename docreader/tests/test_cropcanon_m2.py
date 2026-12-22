"""CropCanon M2 tests: preflight, DOCX OMML/Symbol/afchunk.mht, PDF 5-way routing & VLM half-split."""

from __future__ import annotations

import io
import unittest
from unittest.mock import patch
import zipfile

try:
    import fitz  # type: ignore
except ImportError:  # pragma: no cover - stock docreader container uses pypdfium2 + Pillow
    fitz = None

from docx import Document as PythonDocxDocument
from docx.oxml import parse_xml
from PIL import Image

from docreader.parser.docx2_parser import Docx2Parser
from docreader.parser.omml_converter import convert_omml_xml
from docreader.parser.parser import Parser
import docreader.parser.pdf_parser as pdf_parser_mod
from docreader.parser.pdf_parser import (
    PAGE_CLASS_GARBLED,
    PAGE_CLASS_GRAPHIC,
    PAGE_CLASS_SCAN,
    PAGE_CLASS_TABLE,
    PAGE_CLASS_TEXT,
    PDFParser,
    _classify_page,
    classify_page_5way,
    transcribe_blind_pages_with_half_split,
)
from docreader.parser.preflight import (
    ERR_CNKI_CAJ_UNSUPPORTED,
    ERR_PDF_INVALID_MAGIC,
    ERR_PDF_SUSPECT_COVER_OR_EMPTY,
    ERR_PDF_TRUNCATED_EOF,
    PDFIUM_LOCK,
    PreflightError,
    preflight_file,
    scan_text_quality,
)
from docreader.parser.symbol_fonts import normalize_symbol_pua_text


def _escape_pdf_literal(text: str) -> str:
    return text.replace("\\", "\\\\").replace("(", "\\(").replace(")", "\\)")


def _build_pdf_without_fitz(pages: list[dict]) -> bytes:
    """Pure-Python PDF 1.7 builder supporting text lines and DCTDecode JPEG boxes."""
    objects: list[bytes] = [
        b"<< /Type /Catalog /Pages 2 0 R >>",
        b"",  # placeholder for /Pages
        b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
    ]
    page_obj_nums: list[int] = []

    for spec in pages:
        img_obj_num = None
        if spec.get("image_box"):
            img = Image.new("RGB", (320, 320), color=spec.get("image_color", (210, 225, 210)))
            buf = io.BytesIO()
            img.save(buf, format="JPEG", quality=85)
            jpeg_bytes = buf.getvalue()
            img_obj = (
                f"<< /Type /XObject /Subtype /Image /Width 320 /Height 320 "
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


def _make_pdf_bytes(
    pages: list[dict],
    *,
    pad_bytes: int = 0,
) -> bytes:
    """Create a real multi-page PDF with text and/or full-page images."""
    if fitz is not None:
        doc = fitz.open()
        for spec in pages:
            page = doc.new_page(width=595, height=842)
            if spec.get("image_box"):
                img = Image.new("RGB", (320, 320), color=spec.get("image_color", (210, 225, 210)))
                buf = io.BytesIO()
                img.save(buf, format="PNG")
                rect = fitz.Rect(*spec["image_box"])
                page.insert_image(rect, stream=buf.getvalue())
            for line_idx, text in enumerate(spec.get("lines", [])):
                y = 80 + line_idx * 24
                page.insert_text((60, y), text, fontsize=11, fontname="helv")
        raw = doc.tobytes()
        doc.close()
    else:
        raw = _build_pdf_without_fitz(pages)

    if pad_bytes > len(raw):
        eof_pos = raw.rfind(b"%%EOF")
        pad = b"\n%" + (b"0" * (pad_bytes - len(raw) + 64)) + b"\n"
        raw = raw[:eof_pos] + pad + raw[eof_pos:]
    return raw


def _make_docx_with_omml_and_symbol() -> bytes:
    """Build a real .docx containing an OMML fraction+superscript equation and Symbol PUA glyphs."""
    doc = PythonDocxDocument()
    doc.add_paragraph("Sugarcane Brix and Yield Analysis")

    p_formula = doc.add_paragraph("Sucrose yield model: ")
    omml_xml = (
        '<m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">'
        "  <m:r><m:t>Y=</m:t></m:r>"
        "  <m:f>"
        "    <m:num>"
        "      <m:sSub><m:e><m:r><m:t>S</m:t></m:r></m:e><m:sub><m:r><m:t>b</m:t></m:r></m:sub></m:sSub>"
        "      <m:r><m:t>\u00d7W</m:t></m:r>"
        "    </m:num>"
        "    <m:den>"
        "      <m:sSup><m:e><m:r><m:t>A</m:t></m:r></m:e><m:sup><m:r><m:t>2</m:t></m:r></m:sup></m:sSup>"
        "    </m:den>"
        "  </m:f>"
        "</m:oMath>"
    )
    p_formula._p.append(parse_xml(omml_xml))

    p_sym = doc.add_paragraph("Agronomy thresholds: ")
    run_xml = (
        '<w:r xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
        '  <w:rPr><w:rFonts w:ascii="Symbol" w:hAnsi="Symbol"/></w:rPr>'
        '  <w:t>\uf061 = 0.05, T = 28\uf0b0C \uf0b1 1.5\uf0b0C, Brix \uf0b3 14.5% \uf0ae high sucrose</w:t>'
        "</w:r>"
    )
    p_sym._p.append(parse_xml(run_xml))

    p_wsym = doc.add_paragraph("Concentration: 50 ")
    wsym_xml = (
        '<w:r xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
        '  <w:sym w:font="Symbol" w:char="F06D"/>'
        '  <w:t>mol </w:t>'
        '  <w:sym w:font="Symbol" w:char="F0B4"/>'
        '  <w:t> 10 L</w:t>'
        "</w:r>"
    )
    p_wsym._p.append(parse_xml(wsym_xml))

    buf = io.BytesIO()
    doc.save(buf)
    return buf.getvalue()


def _make_docx_with_afchunk_mht() -> bytes:
    """Build a .docx whose standard body is empty and whose real content lives in word/afchunk.mht."""
    doc = PythonDocxDocument()
    buf = io.BytesIO()
    doc.save(buf)

    mht_payload = (
        "MIME-Version: 1.0\r\n"
        'Content-Type: multipart/related; boundary="----=_NextPart_CropCanon"\r\n'
        "\r\n"
        "------=_NextPart_CropCanon\r\n"
        "Content-Type: text/html; charset=utf-8\r\n"
        "Content-Transfer-Encoding: 8bit\r\n"
        "\r\n"
        "<html><body>"
        "<h1>Guangxi Sugarcane Ratoon Yield Bulletin</h1>"
        "<p>Cultivar Guitang 42 achieved 108.4 t/ha under drip fertigation with sucrose content 14.9%.</p>"
        "</body></html>\r\n"
        "------=_NextPart_CropCanon--\r\n"
    ).encode("utf-8")

    out = io.BytesIO()
    with zipfile.ZipFile(io.BytesIO(buf.getvalue()), "r") as zin:
        with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as zout:
            for item in zin.infolist():
                zout.writestr(item, zin.read(item.filename))
            zout.writestr("word/afchunk.mht", mht_payload)
    return out.getvalue()


class TestPreflightValidation(unittest.TestCase):
    def test_shared_pdfium_lock_between_preflight_and_pdf_parser(self):
        self.assertIs(pdf_parser_mod._PDFIUM_LOCK, PDFIUM_LOCK)

    def test_streaming_parser_stub_forwarded_while_real_registry_enforces_preflight(self):
        from docreader.models.document import Document
        from docreader.parser.base_parser import BaseParser
        from docreader.parser.stream import ParsedDocumentStream, StreamedImage

        class _StubStreamingParser(BaseParser):
            def parse_into_text(self, content: bytes) -> Document:
                return Document(content="parsed")

            def parse_stream(self, content: bytes) -> ParsedDocumentStream:
                return ParsedDocumentStream(
                    document=Document(content="streamed"),
                    image_count=1,
                    images=iter([StreamedImage("images/page.jpg", b"jpeg")]),
                )

        class _StubRegistry:
            def get_parser_class(self, engine: str, file_type: str):
                return _StubStreamingParser

        stub_facade = Parser()
        stub_facade.registry = _StubRegistry()
        stream = stub_facade.parse_file_stream("scan.pdf", "pdf", b"%PDF-data")
        self.assertEqual(stream.document.content, "streamed")
        self.assertEqual(stream.image_count, 1)

        with self.assertRaises(PreflightError) as exc_info:
            Parser().parse_file_stream("scan.pdf", "pdf", b"%PDF-data")
        self.assertEqual(exc_info.exception.code, ERR_PDF_TRUNCATED_EOF)

    def test_fitz_free_pdf_builder_produces_parseable_hybrid_pdf(self):
        raw = _build_pdf_without_fitz(
            [
                {
                    "lines": [
                        "1. Introduction",
                        "Sugarcane cultivar ROC22 demonstrated high sucrose accumulation in Guangxi.",
                        "References",
                        "Smith et al. (2024) Agronomy Journal 116: 120-134.",
                    ]
                },
                {"image_box": (20, 20, 575, 820), "lines": []},
            ]
        )
        doc = PDFParser(file_name="nofitz.pdf", file_type="pdf").parse_into_text(raw)
        self.assertEqual(doc.metadata["page_classes"]["1"], PAGE_CLASS_TEXT)
        self.assertEqual(doc.metadata["page_classes"]["2"], PAGE_CLASS_SCAN)
        self.assertIs(doc.metadata["parse_risk"], True)

    def test_rejects_html_masquerading_as_pdf(self):
        html_bytes = b"<!DOCTYPE html><html><body>Access Denied - Please log in</body></html>"
        with self.assertRaises(PreflightError) as exc_info:
            preflight_file(html_bytes, file_name="paper.pdf", file_type="pdf")
        self.assertEqual(exc_info.exception.code, ERR_PDF_INVALID_MAGIC)
        self.assertIs(exc_info.exception.details["looks_like_html"], True)

        with self.assertRaises(PreflightError) as facade_exc:
            Parser().parse_file("paper.pdf", "pdf", html_bytes)
        self.assertEqual(facade_exc.exception.code, ERR_PDF_INVALID_MAGIC)

    def test_rejects_truncated_pdf_missing_eof(self):
        pdf_bytes = _make_pdf_bytes(
            [
                {"lines": ["Page 1 of sugarcane experiment"]},
                {"lines": ["Page 2 of sugarcane experiment"]},
            ],
            pad_bytes=60_000,
        )
        truncated = pdf_bytes[: pdf_bytes.rfind(b"%%EOF")]
        with self.assertRaises(PreflightError) as exc_info:
            preflight_file(truncated, file_name="truncated.pdf", file_type="pdf")
        self.assertEqual(exc_info.exception.code, ERR_PDF_TRUNCATED_EOF)

    def test_rejects_tiny_and_single_page_suspect_cover_pdfs(self):
        tiny_two_page = _make_pdf_bytes(
            [{"lines": ["Page 1"]}, {"lines": ["Page 2"]}],
            pad_bytes=0,
        )
        self.assertLess(len(tiny_two_page), 50_000)
        with self.assertRaises(PreflightError) as exc_small:
            preflight_file(tiny_two_page, file_name="tiny.pdf", file_type="pdf")
        self.assertEqual(exc_small.exception.code, ERR_PDF_SUSPECT_COVER_OR_EMPTY)

        large_single_page = _make_pdf_bytes(
            [{"lines": ["Publisher single-page cover preview only."]}],
            pad_bytes=65_000,
        )
        with self.assertRaises(PreflightError) as exc_single:
            preflight_file(large_single_page, file_name="cover.pdf", file_type="pdf")
        self.assertEqual(exc_single.exception.code, ERR_PDF_SUSPECT_COVER_OR_EMPTY)
        self.assertEqual(exc_single.exception.details["page_count"], 1)

        valid_pdf = _make_pdf_bytes(
            [
                {"lines": ["Page 1: Field trial setup for sugarcane cultivar ROC22."]},
                {"lines": ["Page 2: Sucrose content averaged 14.6% across replications."]},
            ],
            pad_bytes=55_000,
        )
        report = preflight_file(valid_pdf, file_name="valid_paper.pdf", file_type="pdf")
        self.assertIs(report.ok, True)
        self.assertEqual(report.page_count, 2)

    def test_intercepts_cnki_caj_family_headers(self):
        for magic in (b"CAJ", b"KDH", b"NH", b"TEB"):
            with self.subTest(magic=magic):
                payload = magic + b"\x00\x01\x02CNKI proprietary stream" + (b"\x00" * 60_000)
                with self.assertRaises(PreflightError) as exc_info:
                    Parser().parse_file("thesis.pdf", "pdf", payload)
                self.assertEqual(exc_info.exception.code, ERR_CNKI_CAJ_UNSUPPORTED)
                self.assertTrue(
                    "CAJViewer" in exc_info.exception.message
                    or "caj2pdf" in exc_info.exception.message
                )
                self.assertEqual(
                    exc_info.exception.details["detected_format"],
                    magic.decode("ascii"),
                )

    def test_post_parse_text_quality_scanner(self):
        clean = scan_text_quality("Sugarcane cultivar ROC22 yielded 102.5 t/ha in Guangxi trials.")
        self.assertIs(clean.parse_risk, False)
        self.assertGreater(clean.quality_score, 0.95)

        pua_bad = scan_text_quality("Normal text with \ue001\ue002 broken glyph run in body.")
        self.assertIs(pua_bad.pua_garbled, True)
        self.assertIs(pua_bad.parse_risk, True)
        self.assertTrue(any("pua_garbled" in r for r in pua_bad.risk_reasons))

        noisy = scan_text_quality("Yield \ufffd\ufffd\ufffd\ufffd\ufffd\x01\x02\x03\x04\x05 data")
        self.assertIs(noisy.parse_risk, True)
        self.assertEqual(noisy.replacement_char_count, 5)
        self.assertEqual(noisy.control_char_count, 5)


class TestDocxOmmlSymbolAndMht(unittest.TestCase):
    def test_omml_symbol_pua_restoration(self):
        docx_bytes = _make_docx_with_omml_and_symbol()
        doc = Docx2Parser(file_name="agronomy_formula.docx", file_type="docx").parse_into_text(
            docx_bytes
        )
        self.assertIn(r"\frac{", doc.content)
        self.assertIn("S_{b}", doc.content)
        self.assertIn("A^{2}", doc.content)
        self.assertIn("$", doc.content)
        self.assertIn("\u03b1", doc.content)
        self.assertIn("\u00b0", doc.content)
        self.assertIn("\u00b1", doc.content)
        self.assertIn("\u2265", doc.content)
        self.assertIn("\u2192", doc.content)
        self.assertIn("\u03bc", doc.content)
        self.assertIn("\u00d7", doc.content)
        self.assertFalse(any(0xF000 <= ord(c) <= 0xF0FF for c in doc.content))
        self.assertIs(doc.metadata["has_omml"], True)
        self.assertIs(doc.metadata["has_symbol_or_pua"], True)

    def test_afchunk_mht_fallback_avoids_zero_chunks(self):
        docx_bytes = _make_docx_with_afchunk_mht()
        doc = Docx2Parser(file_name="cnki_bulletin.docx", file_type="docx").parse_into_text(
            docx_bytes
        )
        self.assertGreater(len(doc.content.strip()), 40)
        self.assertIn("Guitang 42", doc.content)
        self.assertIn("108.4 t/ha", doc.content)
        self.assertEqual(doc.metadata.get("docx_fallback"), "afchunk_mht")

    def test_standalone_omml_and_symbol_helpers(self):
        xml = (
            '<m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">'
            "<m:rad><m:e><m:r><m:t>x+1</m:t></m:r></m:e></m:rad>"
            "</m:oMath>"
        )
        formulas = convert_omml_xml(xml)
        self.assertEqual(formulas, [r"\sqrt{x+1}"])
        self.assertEqual(normalize_symbol_pua_text("\uf0b1\uf0b4\uf0b3\uf0a3"), "\u00b1\u00d7\u2265\u2264")

    def test_omml_unknown_attributes_with_literal_percent_do_not_crash(self):
        xml = (
            '<m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">'
            '  <m:acc><m:accPr><m:chr m:val="%s%d%q"/></m:accPr><m:e><m:r><m:t>x</m:t></m:r></m:e></m:acc>'
            '  <m:bar><m:barPr><m:pos m:val="50%s%z"/></m:barPr><m:e><m:r><m:t>y</m:t></m:r></m:e></m:bar>'
            '  <m:f><m:fPr><m:type m:val="100%bad"/></m:fPr><m:num><m:r><m:t>a</m:t></m:r></m:num><m:den><m:r><m:t>b</m:t></m:r></m:den></m:f>'
            '  <m:groupChr><m:groupChrPr><m:chr m:val="%s%x"/></m:groupChrPr><m:e><m:r><m:t>z</m:t></m:r></m:e></m:groupChr>'
            "</m:oMath>"
        )
        formulas = convert_omml_xml(xml)
        self.assertEqual(len(formulas), 1)
        self.assertIn(r"\hat{x}", formulas[0])
        self.assertIn(r"\overline{y}", formulas[0])
        self.assertIn(r"\frac{a}{b}", formulas[0])
        self.assertIn(r"\underbrace{z}", formulas[0])


class TestPdfFiveWayRouterAndVlmHalfSplit(unittest.TestCase):
    def test_vlm_callback_releases_pdfium_lock(self):
        import threading
        acquired = threading.Event()
        def transcribe(items):
            def probe():
                with PDFIUM_LOCK:
                    acquired.set()
            worker = threading.Thread(target=probe, daemon=True)
            worker.start()
            if not acquired.wait(2):
                raise RuntimeError("VLM call holds PDFium lock")
            worker.join(2)
            return {pno: "Clean page transcription" for pno, _, _ in items}
        raw = _make_pdf_bytes([{"image_box": (20, 20, 575, 820), "lines": []}], pad_bytes=55_000)
        result = PDFParser(file_name="lock.pdf", file_type="pdf", vlm_transcribe_fn=transcribe).parse_into_text(raw)
        self.assertTrue(acquired.is_set())
        self.assertEqual(result.metadata.get("vlm_recovered_pages"), [1])

    def test_five_way_classification(self):
        self.assertEqual(
            _classify_page(0.02, 500, text="Sugarcane sucrose content reached 14.8% in Guangxi."),
            PAGE_CLASS_TEXT,
        )
        # Clean plain-English text with low stopword overlap (CropBox regression) stays TEXT
        cropbox_text = (
            " ".join(["Visible source evidence remains inside crop boundary"] * 5)
            + " Outside-note"
        )
        self.assertEqual(_classify_page(0.0, len(cropbox_text), text=cropbox_text), PAGE_CLASS_TEXT)

        # Corrupted Caesar-shifted / vowel-less ASCII gibberish triggers GARBLED
        corrupted_en = " ".join(["xkqz", "pltr", "vwxz", "bcdfgh", "mnpqr"] * 6)
        route_corrupt, corrupt_reasons = classify_page_5way(
            0.0, len(corrupted_en), text=corrupted_en
        )
        self.assertEqual(route_corrupt, PAGE_CLASS_GARBLED)
        self.assertTrue(any("english_gibberish" in r for r in corrupt_reasons))

        table_text = "| Cultivar | Yield (t/ha) | Sucrose (%) |\n|---|---|---|\n| ROC22 | 98.5 | 14.6 |"
        self.assertEqual(_classify_page(0.0, len(table_text), text=table_text), PAGE_CLASS_TABLE)

        self.assertEqual(
            _classify_page(0.0, 200, text="Clean prefix \ue010\ue011 broken glyphs"),
            PAGE_CLASS_GARBLED,
        )
        pua_ratio_span = "a\ue010b\ue011cdefghij"
        route, reasons = classify_page_5way(
            0.0, 200, text="Normal header " * 10, spans=["Normal header", pua_ratio_span]
        )
        self.assertEqual(route, PAGE_CLASS_GARBLED)
        self.assertTrue(any("pua_span_garbled" in r for r in reasons))

        self.assertEqual(_classify_page(0.95, 100, text="noisy ocr"), PAGE_CLASS_SCAN)
        self.assertEqual(_classify_page(0.32, 20, text="Fig 1. Field map"), PAGE_CLASS_GRAPHIC)

    def test_vlm_half_split_batch_retry_4_to_2_to_1(self):
        items = [
            (1, PAGE_CLASS_GARBLED, b"img1"),
            (2, PAGE_CLASS_GARBLED, b"img2"),
            (3, PAGE_CLASS_SCAN, b"img3"),
            (4, PAGE_CLASS_GRAPHIC, b"img4"),
        ]
        seen_batch_sizes: list[int] = []

        def flaky_vlm(batch):
            seen_batch_sizes.append(len(batch))
            if len(batch) > 1:
                raise RuntimeError("context_length_exceeded")
            pno = batch[0][0]
            if pno == 3:
                raise RuntimeError("unreadable_scan_page")
            return {pno: f"Recovered clean text for page {pno}"}

        outcome = transcribe_blind_pages_with_half_split(items, flaky_vlm, batch_size=4)
        self.assertIn([4, 2, 2], outcome["split_events"])
        self.assertEqual(outcome["split_events"].count([2, 1, 1]), 2)
        self.assertEqual(
            outcome["recovered"],
            {
                1: "Recovered clean text for page 1",
                2: "Recovered clean text for page 2",
                4: "Recovered clean text for page 4",
            },
        )
        self.assertIn(3, outcome["failed"])
        self.assertIn("unreadable_scan_page", outcome["failed"][3])

    def test_scan_review_layer_preserves_page_risk_and_image(self):
        lines = [
            "Sugarcane varieties showed different responses during irrigation.",
            "Researchers measured sucrose accumulation throughout September.",
            "Experimental plots included contrasting fertilizer treatments.",
            "Harvest measurements confirmed substantial cultivar differences.",
            "Additional observations compared rainfall patterns across growing seasons.",
        ]
        scan = {"image_box": (0, 0, 595, 842), "lines": lines}
        native = {"lines": ["Field observations from the experimental station."]}

        def parse(pages, **options):
            return PDFParser(file_name="review.pdf", file_type="pdf", **options).parse_into_text(
                _build_pdf_without_fitz(pages)
            )

        doc = parse([native, scan, native, native])
        self.assertTrue(doc.metadata["parse_risk"])
        self.assertEqual(doc.metadata["page_classes"]["2"], PAGE_CLASS_SCAN)
        self.assertEqual(doc.metadata["vlm_recovered_pages"], [])
        self.assertIn("review_page_2.jpg", doc.content)
        self.assertTrue(any("vlm_unavailable" in r for r in doc.metadata["risk_reasons"]))
        review = [b for b in doc.source_blocks if b["locator"].get("transcribed_by") == "embedded_review"]
        self.assertEqual(len(review), 1)
        block = review[0]
        self.assertTrue(block["locator"]["parse_risk"])
        self.assertEqual(block["locator"]["page"], 2)
        self.assertIn(lines[0], doc.content[block["start"]:block["end"]])

        mixed = parse([native, scan, native, native, native])
        self.assertFalse(mixed.metadata["parse_risk"])
        self.assertNotIn(lines[0], mixed.content)
        recovered = parse([native, scan], vlm_transcribe_fn=lambda batch: {
            n: "Verified visual transcription of field measurements and harvest records."
            for n, _, _ in batch
        })
        self.assertEqual(recovered.metadata["vlm_recovered_pages"], [2])
        self.assertNotIn(lines[0], recovered.content)

    def test_scan_review_rejects_sparse_corrupt_and_repetitive_layers(self):
        for text in ("Short caption", "broken \ue111\ue112 words " * 40, "Repeated caption. " * 30):
            self.assertFalse(pdf_parser_mod._usable_scan_review_text(text))
        self.assertTrue(pdf_parser_mod._usable_scan_review_text(
            "不同品种的甘蔗生长速度存在差异，试验记录了各地块的降雨量和土壤水分。"
            "研究人员在成熟期测量蔗茎长度、直径、单茎重量及糖分含量，并按种植时间分组比较。"
            "收获后按照田间调查编号整理试验数据，结合当地气象观测结果分析产量变化。"
            "对照组保持常规灌溉水平，其余地块设置不同灌水量，记录叶片生长状况与根系分布情况。"
            "最终统计各个处理的有效茎数与单位面积产量，分别列出各项指标。"
        ))

    def test_hybrid_pdf_preserves_bbox_tags_references_and_marks_parse_risk(self):
        pdf_bytes = _make_pdf_bytes(
            [
                {
                    "lines": [
                        "1. Introduction",
                        "Sugarcane cultivar ROC22 demonstrated high sucrose accumulation in Guangxi.",
                        "References",
                        "Smith et al. (2024) Agronomy Journal 116: 120-134.",
                    ]
                },
                {
                    "image_box": (20, 20, 575, 820),
                    "lines": [],
                },
            ],
            pad_bytes=55_000,
        )

        doc_no_vlm = PDFParser(
            file_name="hybrid_sugarcane.pdf",
            file_type="pdf",
            preflight_strict_cover=True,
        ).parse_into_text(pdf_bytes)

        self.assertIs(doc_no_vlm.metadata["parse_risk"], True)
        self.assertGreaterEqual(doc_no_vlm.metadata["parse_quality_score"], 0.0)
        self.assertLess(doc_no_vlm.metadata["parse_quality_score"], 1.0)
        self.assertTrue(any("page_2:SCAN" in r for r in doc_no_vlm.metadata["risk_reasons"]))
        self.assertEqual(doc_no_vlm.metadata["page_classes"]["1"], PAGE_CLASS_TEXT)
        self.assertEqual(doc_no_vlm.metadata["page_classes"]["2"], PAGE_CLASS_SCAN)
        self.assertIn("hybrid_sugarcane_page_2.jpg", doc_no_vlm.content)
        self.assertIn("images/hybrid_sugarcane_page_2.jpg", doc_no_vlm.images)

        p1_boxed = [
            b
            for b in doc_no_vlm.source_blocks
            if b["locator"].get("page") == 1 and b["locator"].get("bbox")
        ]
        self.assertGreaterEqual(len(p1_boxed), 1)
        for b in p1_boxed:
            x0, y0, x1, y1 = b["locator"]["bbox"]
            self.assertTrue(0.0 <= x0 < x1 <= 1.0)
            self.assertTrue(0.0 <= y0 < y1 <= 1.0)
        ref_blocks = [
            b
            for b in doc_no_vlm.source_blocks
            if b["locator"].get("section_type") == "references"
        ]
        self.assertGreaterEqual(len(ref_blocks), 1)
        self.assertGreaterEqual(doc_no_vlm.metadata["section_stats"].get("references", 0), 1)

        def mock_vlm(batch):
            return {
                pno: "Transcribed Table 1: Sucrose content of ROC22 reached 14.9% in Baise."
                for pno, _cls, _img in batch
            }

        doc_with_vlm = PDFParser(
            file_name="hybrid_sugarcane.pdf",
            file_type="pdf",
            preflight_strict_cover=True,
            vlm_transcribe_fn=mock_vlm,
        ).parse_into_text(pdf_bytes)
        self.assertIs(doc_with_vlm.metadata["parse_risk"], False)
        self.assertEqual(doc_with_vlm.metadata["vlm_recovered_pages"], [2])
        self.assertIn("14.9% in Baise", doc_with_vlm.content)

    def test_parse_stream_unexpected_exception_fallback_marks_parse_risk(self):
        pdf_bytes = _make_pdf_bytes(
            [
                {"lines": ["Page 1 sugarcane agronomic trial summary."]},
                {"lines": ["Page 2 sucrose accumulation results."]},
            ],
            pad_bytes=55_000,
        )

        def boom(*_args, **_kwargs):
            raise RuntimeError("simulated_pdfium_crash")

        parser = PDFParser(
            file_name="fallback_stream.pdf",
            file_type="pdf",
            preflight_strict_cover=True,
        )
        with patch.object(parser, "_route_locked", side_effect=boom):
            stream = parser.parse_stream(pdf_bytes)

        self.assertIs(stream.document.metadata["parse_risk"], True)
        self.assertAlmostEqual(stream.document.metadata["parse_quality_score"], 0.3)
        self.assertIn(
            "pdf_router_exception_fallback_to_scanned",
            stream.document.metadata["risk_reasons"],
        )

    def test_clean_long_scholarly_paper_is_not_falsely_quarantined(self):
        # 1) Long clean paper (50k chars) with 14 stray PDF control chars (~0.028%) stays clean.
        long_clean = ("Sugarcane sucrose accumulation and QTL mapping in Guangxi. " * 900) + ("\x0c" * 14)
        report = scan_text_quality(long_clean)
        self.assertIs(report.parse_risk, False)
        self.assertGreater(report.quality_score, 0.99)

        # 2) Isolated single-char ORCID/symbol PUA glyphs in PNAS author bylines stay TEXT.
        pnas_body = "Maize 6-phosphogluconate dehydrogenase enhances grain yield under heat stress. " * 60
        pnas_spans = [
            "Author A\ue840, Author B\ue840",
            "Author C\ue840, Author D\ue840",
            pnas_body,
        ]
        route, _reasons = classify_page_5way(0.05, len(pnas_body), text=pnas_body, spans=pnas_spans)
        self.assertEqual(route, PAGE_CLASS_TEXT)

        # 3) Paper page with a half-page figure (ratio 0.54) plus rich body text stays TEXT.
        fig_route, _ = classify_page_5way(0.54, 1800, text=pnas_body)
        self.assertEqual(fig_route, PAGE_CLASS_TEXT)

        # 4) 10-page native text paper with 1 unrecovered full-page figure plate (10% < 25%) stays non-quarantined.
        pages = [
            {"lines": [f"Page {p}: Sugarcane comparative genomics and SSR marker validation."]}
            for p in range(1, 10)
        ]
        pages.append({"image_box": (20, 20, 575, 820), "lines": []})
        raw = _build_pdf_without_fitz(pages)
        doc = PDFParser(file_name="paper_with_one_plate.pdf", file_type="pdf").parse_into_text(raw)
        self.assertEqual(doc.metadata["page_classes"]["10"], PAGE_CLASS_SCAN)
        self.assertIs(doc.metadata["parse_risk"], False)
        self.assertGreaterEqual(doc.metadata["parse_quality_score"], 0.90)

    def test_partial_unreadable_page_objects_preserve_intact_pages(self):
        import pypdfium2 as pdfium
        from docreader.parser.pdf_parser import PAGE_CLASS_UNREADABLE

        # 4-page PDF with 1 broken page kid (25% -> extracts 3 intact pages + flags parse_risk)
        raw4 = _build_pdf_without_fitz(
            [
                {"lines": [f"Page {p}: Peanut defatting treatment structural characteristics."]}
                for p in range(1, 5)
            ]
        )
        orig_doc_cls = pdfium.PdfDocument

        class _PartialFailDoc:
            def __init__(self, data, bad_indices):
                self._inner = orig_doc_cls(data)
                self._bad = set(bad_indices)

            def __len__(self):
                return len(self._inner)

            def __getitem__(self, idx):
                if idx in self._bad:
                    raise pdfium.PdfiumError("Failed to load page.")
                return self._inner[idx]

            def close(self):
                self._inner.close()

        with patch.object(
            pdfium, "PdfDocument", side_effect=lambda data: _PartialFailDoc(data, {1})
        ):
            doc4 = PDFParser(file_name="jia_partial.pdf", file_type="pdf").parse_into_text(raw4)

        self.assertIn("Page 1", doc4.content)
        self.assertIn("Page 3", doc4.content)
        self.assertIn("Page 4", doc4.content)
        self.assertNotIn("Page 2", doc4.content)
        self.assertEqual(doc4.metadata["page_classes"]["2"], PAGE_CLASS_UNREADABLE)
        self.assertEqual(doc4.metadata["unreadable_page_count"], 1)
        self.assertEqual(doc4.metadata["text_page_count"], 3)
        self.assertIs(doc4.metadata["parse_risk"], True)
        self.assertTrue(
            any("page_2:UNREADABLE:page_load_failed" in r for r in doc4.metadata["risk_reasons"])
        )

        # 10-page PDF with 1 broken page kid (10% < 25% -> extracts 9 intact pages, non-quarantined)
        raw10 = _build_pdf_without_fitz(
            [
                {"lines": [f"Page {p}: White tea flavor volatile organic compound analysis."]}
                for p in range(1, 11)
            ]
        )
        with patch.object(
            pdfium, "PdfDocument", side_effect=lambda data: _PartialFailDoc(data, {2})
        ):
            doc10 = PDFParser(file_name="tea_partial.pdf", file_type="pdf").parse_into_text(raw10)
        self.assertEqual(doc10.metadata["unreadable_page_count"], 1)
        self.assertEqual(doc10.metadata["text_page_count"], 9)
        self.assertIs(doc10.metadata["parse_risk"], False)

        # When ALL pages fail to load, parser must still raise (never return empty completed doc)
        with patch.object(
            pdfium, "PdfDocument", side_effect=lambda data: _PartialFailDoc(data, {0, 1, 2, 3})
        ), patch("docreader.parser.pdf_parser._render_pages_parallel", return_value=None):
            with self.assertRaises(pdfium.PdfiumError):
                PDFParser(file_name="all_bad.pdf", file_type="pdf").parse_into_text(raw4)

    def test_preflight_allows_compact_valid_text_pdf_while_blocking_stubs(self):
        from docreader.parser.preflight import PreflightConfig

        compact_valid = _make_pdf_bytes(
            [
                {
                    "lines": [
                        "Sugarcane cultivar ROC22 ratoon stunting disease field assay report.",
                        "Average sucrose content reached 14.8% across Guangxi plots.",
                    ]
                }
            ],
            pad_bytes=0,
        )
        self.assertLess(len(compact_valid), 50_000)
        cfg_one_page = PreflightConfig(
            enabled=True,
            min_pdf_bytes=50_000,
            min_pdf_pages=1,
            check_eof=True,
            reject_suspect_cover=True,
        )
        report = preflight_file(
            compact_valid,
            file_name="compact_valid.pdf",
            file_type="pdf",
            config=cfg_one_page,
        )
        self.assertIs(report.ok, True)
        self.assertEqual(report.page_count, 1)

        # Tiny stub with almost no readable text must still be rejected
        compact_stub = _make_pdf_bytes([{"lines": ["Cover"]}], pad_bytes=0)
        with self.assertRaises(PreflightError) as exc_stub:
            preflight_file(
                compact_stub,
                file_name="stub.pdf",
                file_type="pdf",
                config=cfg_one_page,
            )
        self.assertEqual(exc_stub.exception.code, ERR_PDF_SUSPECT_COVER_OR_EMPTY)


if __name__ == "__main__":
    unittest.main()
