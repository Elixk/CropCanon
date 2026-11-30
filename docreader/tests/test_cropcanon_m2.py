"""CropCanon M2 tests: preflight, DOCX OMML/Symbol/afchunk.mht, PDF 5-way routing & VLM half-split."""

from __future__ import annotations

import io
import zipfile

import fitz
import pytest
from docx import Document as PythonDocxDocument
from docx.oxml import parse_xml
from PIL import Image

from docreader.parser.docx2_parser import Docx2Parser
from docreader.parser.omml_converter import convert_omml_xml
from docreader.parser.parser import Parser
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
    PreflightConfig,
    PreflightError,
    analyze_pua_text,
    preflight_file,
    scan_text_quality,
)
from docreader.parser.symbol_fonts import normalize_symbol_pua_text


def _make_pdf_bytes(
    pages: list[dict],
    *,
    pad_bytes: int = 0,
) -> bytes:
    """Create a real multi-page PDF using PyMuPDF with text and/or full-page images."""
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
    if pad_bytes > len(raw):
        # Insert harmless PDF comment padding before the final %%EOF trailer.
        eof_pos = raw.rfind(b"%%EOF")
        pad = b"\n%" + (b"0" * (pad_bytes - len(raw) + 64)) + b"\n"
        raw = raw[:eof_pos] + pad + raw[eof_pos:]
    return raw


def _make_docx_with_omml_and_symbol() -> bytes:
    """Build a real .docx containing an OMML fraction+superscript equation and Symbol PUA glyphs."""
    doc = PythonDocxDocument()
    doc.add_paragraph("Sugarcane Brix and Yield Analysis")

    # Paragraph containing inline OMML formula: Y = (S_b * W) / A^2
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

    # Paragraph with Word Symbol PUA codepoints: U+F061 (alpha), U+F0B1 (+/-), U+F0B0 (degree), U+F0B3 (>=), U+F0AE (->)
    p_sym = doc.add_paragraph("Agronomy thresholds: ")
    run_xml = (
        '<w:r xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
        '  <w:rPr><w:rFonts w:ascii="Symbol" w:hAnsi="Symbol"/></w:rPr>'
        '  <w:t>\uf061 = 0.05, T = 28\uf0b0C \uf0b1 1.5\uf0b0C, Brix \uf0b3 14.5% \uf0ae high sucrose</w:t>'
        "</w:r>"
    )
    p_sym._p.append(parse_xml(run_xml))

    # Word <w:sym> element encoding mu (0xF06D) and multiplication sign (0xF0B4)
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


class TestPreflightValidation:
    def test_rejects_html_masquerading_as_pdf(self):
        html_bytes = b"<!DOCTYPE html><html><body>Access Denied - Please log in</body></html>"
        with pytest.raises(PreflightError) as exc_info:
            preflight_file(html_bytes, file_name="paper.pdf", file_type="pdf")
        assert exc_info.value.code == ERR_PDF_INVALID_MAGIC
        assert exc_info.value.details["looks_like_html"] is True

        # Also rejected through Parser facade before any chunking occurs
        with pytest.raises(PreflightError) as facade_exc:
            Parser().parse_file("paper.pdf", "pdf", html_bytes)
        assert facade_exc.value.code == ERR_PDF_INVALID_MAGIC

    def test_rejects_truncated_pdf_missing_eof(self):
        pdf_bytes = _make_pdf_bytes(
            [
                {"lines": ["Page 1 of sugarcane experiment"]},
                {"lines": ["Page 2 of sugarcane experiment"]},
            ],
            pad_bytes=60_000,
        )
        truncated = pdf_bytes[: pdf_bytes.rfind(b"%%EOF")]
        with pytest.raises(PreflightError) as exc_info:
            preflight_file(truncated, file_name="truncated.pdf", file_type="pdf")
        assert exc_info.value.code == ERR_PDF_TRUNCATED_EOF

    def test_rejects_tiny_and_single_page_suspect_cover_pdfs(self):
        tiny_two_page = _make_pdf_bytes(
            [{"lines": ["Page 1"]}, {"lines": ["Page 2"]}],
            pad_bytes=0,
        )
        assert len(tiny_two_page) < 50_000
        with pytest.raises(PreflightError) as exc_small:
            preflight_file(tiny_two_page, file_name="tiny.pdf", file_type="pdf")
        assert exc_small.value.code == ERR_PDF_SUSPECT_COVER_OR_EMPTY

        large_single_page = _make_pdf_bytes(
            [{"lines": ["Publisher single-page cover preview only."]}],
            pad_bytes=65_000,
        )
        with pytest.raises(PreflightError) as exc_single:
            preflight_file(large_single_page, file_name="cover.pdf", file_type="pdf")
        assert exc_single.value.code == ERR_PDF_SUSPECT_COVER_OR_EMPTY
        assert exc_single.value.details["page_count"] == 1

        # Valid 2-page >=50KB PDF passes preflight cleanly
        valid_pdf = _make_pdf_bytes(
            [
                {"lines": ["Page 1: Field trial setup for sugarcane cultivar ROC22."]},
                {"lines": ["Page 2: Sucrose content averaged 14.6% across replications."]},
            ],
            pad_bytes=55_000,
        )
        report = preflight_file(valid_pdf, file_name="valid_paper.pdf", file_type="pdf")
        assert report.ok is True
        assert report.page_count == 2

    @pytest.mark.parametrize("magic", [b"CAJ", b"KDH", b"NH", b"TEB"])
    def test_intercepts_cnki_caj_family_headers(self, magic: bytes):
        payload = magic + b"\x00\x01\x02CNKI proprietary stream" + (b"\x00" * 60_000)
        with pytest.raises(PreflightError) as exc_info:
            Parser().parse_file("thesis.pdf", "pdf", payload)
        assert exc_info.value.code == ERR_CNKI_CAJ_UNSUPPORTED
        assert "CAJViewer" in exc_info.value.message or "caj2pdf" in exc_info.value.message
        assert exc_info.value.details["detected_format"] == magic.decode("ascii")

    def test_post_parse_text_quality_scanner(self):
        clean = scan_text_quality("Sugarcane cultivar ROC22 yielded 102.5 t/ha in Guangxi trials.")
        assert clean.parse_risk is False
        assert clean.quality_score > 0.95

        # PUA threshold: pua_count >= 2 and consecutive >= 2
        pua_bad = scan_text_quality("Normal text with \ue001\ue002 broken glyph run in body.")
        assert pua_bad.pua_garbled is True
        assert pua_bad.parse_risk is True
        assert any("pua_garbled" in r for r in pua_bad.risk_reasons)

        # U+FFFD + control characters
        noisy = scan_text_quality("Yield \ufffd\ufffd\ufffd\ufffd\ufffd\x01\x02\x03\x04\x05 data")
        assert noisy.parse_risk is True
        assert noisy.replacement_char_count == 5
        assert noisy.control_char_count == 5


class TestDocxOmmlSymbolAndMht:
    def test_omml_symbol_pua_restoration(self):
        docx_bytes = _make_docx_with_omml_and_symbol()
        doc = Docx2Parser(file_name="agronomy_formula.docx", file_type="docx").parse_into_text(
            docx_bytes
        )
        assert r"\frac{" in doc.content
        assert "S_{b}" in doc.content
        assert "A^{2}" in doc.content
        assert "$" in doc.content
        # Symbol PUA glyphs mapped to proper agronomy Unicode symbols
        assert "\u03b1" in doc.content  # alpha
        assert "\u00b0" in doc.content  # degree
        assert "\u00b1" in doc.content  # plus-minus
        assert "\u2265" in doc.content  # >=
        assert "\u2192" in doc.content  # arrow
        assert "\u03bc" in doc.content  # mu from <w:sym>
        assert "\u00d7" in doc.content  # multiplication sign from <w:sym>
        # No raw Symbol PUA codepoints left behind
        assert not any(0xF000 <= ord(c) <= 0xF0FF for c in doc.content)
        assert doc.metadata["has_omml"] is True
        assert doc.metadata["has_symbol_or_pua"] is True

    def test_afchunk_mht_fallback_avoids_zero_chunks(self):
        docx_bytes = _make_docx_with_afchunk_mht()
        doc = Docx2Parser(file_name="cnki_bulletin.docx", file_type="docx").parse_into_text(
            docx_bytes
        )
        assert len(doc.content.strip()) > 40
        assert "Guitang 42" in doc.content
        assert "108.4 t/ha" in doc.content
        assert doc.metadata.get("docx_fallback") == "afchunk_mht"

    def test_standalone_omml_and_symbol_helpers(self):
        xml = (
            '<m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">'
            "<m:rad><m:e><m:r><m:t>x+1</m:t></m:r></m:e></m:rad>"
            "</m:oMath>"
        )
        formulas = convert_omml_xml(xml)
        assert formulas == [r"\sqrt{x+1}"]
        assert normalize_symbol_pua_text("\uf0b1\uf0b4\uf0b3\uf0a3") == "\u00b1\u00d7\u2265\u2264"


class TestPdfFiveWayRouterAndVlmHalfSplit:
    def test_five_way_classification(self):
        # TEXT
        assert _classify_page(0.02, 500, text="Sugarcane sucrose content reached 14.8% in Guangxi.") == PAGE_CLASS_TEXT
        # TABLE
        table_text = "| Cultivar | Yield (t/ha) | Sucrose (%) |\n|---|---|---|\n| ROC22 | 98.5 | 14.6 |"
        assert _classify_page(0.0, len(table_text), text=table_text) == PAGE_CLASS_TABLE
        # GARBLED (span-level PUA: count >= 2 and consecutive >= 2)
        assert _classify_page(0.0, 200, text="Clean prefix \ue010\ue011 broken glyphs") == PAGE_CLASS_GARBLED
        # GARBLED (span-level PUA: count >= 2 and ratio >= 5% non-consecutive)
        pua_ratio_span = "a\ue010b\ue011cdefghij"  # 2/12 = 16.7% >= 5%
        route, reasons = classify_page_5way(0.0, 200, text="Normal header " * 10, spans=["Normal header", pua_ratio_span])
        assert route == PAGE_CLASS_GARBLED
        assert any("pua_span_garbled" in r for r in reasons)
        # SCAN
        assert _classify_page(0.95, 100, text="noisy ocr") == PAGE_CLASS_SCAN
        # GRAPHIC (low text + moderate image coverage)
        assert _classify_page(0.32, 20, text="Fig 1. Field map") == PAGE_CLASS_GRAPHIC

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
            # Fail any batch of size > 1, AND fail single page 3 permanently.
            if len(batch) > 1:
                raise RuntimeError("context_length_exceeded")
            pno = batch[0][0]
            if pno == 3:
                raise RuntimeError("unreadable_scan_page")
            return {pno: f"Recovered clean text for page {pno}"}

        outcome = transcribe_blind_pages_with_half_split(items, flaky_vlm, batch_size=4)
        # Verify 4 -> 2+2 -> 1+1+1+1 half-splitting occurred
        assert [4, 2, 2] in outcome["split_events"]
        assert outcome["split_events"].count([2, 1, 1]) == 2
        assert outcome["recovered"] == {
            1: "Recovered clean text for page 1",
            2: "Recovered clean text for page 2",
            4: "Recovered clean text for page 4",
        }
        assert 3 in outcome["failed"]
        assert "unreadable_scan_page" in outcome["failed"][3]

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
                    # Scanned page (full-page image covering > 80% of page area)
                    "image_box": (20, 20, 575, 820),
                    "lines": [],
                },
            ],
            pad_bytes=55_000,
        )

        # Case A: VLM unavailable -> page 1 keeps [0,1] BBox + References tag;
        # page 2 is NOT silently dropped and sets parse_risk=True + risk_reasons.
        doc_no_vlm = PDFParser(
            file_name="hybrid_sugarcane.pdf",
            file_type="pdf",
            preflight_strict_cover=True,
        ).parse_into_text(pdf_bytes)

        assert doc_no_vlm.metadata["parse_risk"] is True
        assert 0.0 <= doc_no_vlm.metadata["parse_quality_score"] < 1.0
        assert any("page_2:SCAN" in r for r in doc_no_vlm.metadata["risk_reasons"])
        assert doc_no_vlm.metadata["page_classes"]["1"] == PAGE_CLASS_TEXT
        assert doc_no_vlm.metadata["page_classes"]["2"] == PAGE_CLASS_SCAN
        # Page 2 must not be silently dropped
        assert "hybrid_sugarcane_page_2.jpg" in doc_no_vlm.content
        assert "images/hybrid_sugarcane_page_2.jpg" in doc_no_vlm.images

        # Verify [0,1] normalized BBox on page 1 and References section annotation
        p1_boxed = [
            b
            for b in doc_no_vlm.source_blocks
            if b["locator"].get("page") == 1 and b["locator"].get("bbox")
        ]
        assert len(p1_boxed) >= 1
        for b in p1_boxed:
            x0, y0, x1, y1 = b["locator"]["bbox"]
            assert 0.0 <= x0 < x1 <= 1.0
            assert 0.0 <= y0 < y1 <= 1.0
        ref_blocks = [
            b
            for b in doc_no_vlm.source_blocks
            if b["locator"].get("section_type") == "references"
        ]
        assert len(ref_blocks) >= 1
        assert doc_no_vlm.metadata["section_stats"].get("references", 0) >= 1

        # Case B: VLM recovers page 2 -> clean parse_risk=False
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
        assert doc_with_vlm.metadata["parse_risk"] is False
        assert doc_with_vlm.metadata["vlm_recovered_pages"] == [2]
        assert "14.9% in Baise" in doc_with_vlm.content

    def test_parse_stream_unexpected_exception_fallback_marks_parse_risk(self, monkeypatch):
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
        monkeypatch.setattr(parser, "_route_locked", boom)

        stream = parser.parse_stream(pdf_bytes)
        assert stream.document.metadata["parse_risk"] is True
        assert stream.document.metadata["parse_quality_score"] == pytest.approx(0.3)
        assert "pdf_router_exception_fallback_to_scanned" in stream.document.metadata["risk_reasons"]
