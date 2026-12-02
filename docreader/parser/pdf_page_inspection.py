"""Render one explicitly requested page, without parsing the entire PDF."""

import base64
import re

from docreader.models.document import Document
from docreader.parser.pdf_parser import _close_pdfium_resource, _render_page_to_jpeg
from docreader.parser.preflight import PDFIUM_LOCK, PreflightConfig, preflight_pdf

PDF_PAGE_FILE_TYPE = "cropcanon-pdf-page"
MAX_PDF_BYTES = 32 << 20
MAX_IMAGE_BYTES = 4 << 20


def inspect_pdf_page(content: bytes, page_value: str) -> Document:
    if not isinstance(page_value, str) or not re.fullmatch(r"[1-9][0-9]{0,8}", page_value):
        raise ValueError("invalid PDF page number")
    if not content or len(content) > MAX_PDF_BYTES:
        raise ValueError("page inspection requires a PDF of at most 32 MiB")
    import pypdfium2 as pdfium

    # A legitimate short document can already be held in storage. Keep byte
    # integrity checks, but do not apply the ingestion preview heuristic here.
    preflight_pdf(content, config=PreflightConfig(enabled=True, check_eof=True, reject_suspect_cover=False), raise_on_error=True)
    page_number = int(page_value)
    with PDFIUM_LOCK:
        pdf = pdfium.PdfDocument(content)
        page = None
        try:
            if page_number > len(pdf):
                raise ValueError("page number exceeds PDF page count")
            page = pdf[page_number - 1]
            image = _render_page_to_jpeg(page, 150 / 72, 85, 2048)
        finally:
            _close_pdfium_resource(page)
            _close_pdfium_resource(pdf)
    if not image or len(image) > MAX_IMAGE_BYTES:
        raise ValueError("PDF page image exceeds inspection budget")
    return Document(
        content=f"PDF page {page_number}",
        images={f"inspection_page_{page_number}.jpg": base64.b64encode(image).decode("ascii")},
        metadata={"cropcanon_rendered_page": page_number},
    )
