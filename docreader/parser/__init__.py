"""
Parser module for CropCanon / WeKnora document processing system.

Uses PEP 562 lazy attribute loading so importing lightweight parser modules
(e.g. ``preflight``, ``pdf_parser``, ``docx2_parser``, ``source_locator``)
does not eagerly require optional third-party converters like ``textract`` or
``trafilatura``.
"""

from __future__ import annotations

import importlib
from typing import Any

_LAZY_EXPORTS: dict[str, tuple[str, str]] = {
    "DocParser": ("docreader.parser.doc_parser", "DocParser"),
    "Docx2Parser": ("docreader.parser.docx2_parser", "Docx2Parser"),
    "ExcelParser": ("docreader.parser.excel_parser", "ExcelParser"),
    "HTMLParser": ("docreader.parser.html_parser", "HTMLParser"),
    "ImageParser": ("docreader.parser.image_parser", "ImageParser"),
    "MarkdownParser": ("docreader.parser.markdown_parser", "MarkdownParser"),
    "Parser": ("docreader.parser.parser", "Parser"),
    "PDFParser": ("docreader.parser.pdf_parser", "PDFParser"),
    "ParserEngineRegistry": ("docreader.parser.registry", "ParserEngineRegistry"),
    "registry": ("docreader.parser.registry", "registry"),
    "WebParser": ("docreader.parser.web_parser", "WebParser"),
    "PreflightConfig": ("docreader.parser.preflight", "PreflightConfig"),
    "PreflightError": ("docreader.parser.preflight", "PreflightError"),
    "preflight_file": ("docreader.parser.preflight", "preflight_file"),
    "preflight_pdf": ("docreader.parser.preflight", "preflight_pdf"),
    "scan_text_quality": ("docreader.parser.preflight", "scan_text_quality"),
}

__all__ = list(_LAZY_EXPORTS.keys())


def __getattr__(name: str) -> Any:
    target = _LAZY_EXPORTS.get(name)
    if target is None:
        raise AttributeError(f"module {__name__!r} has no attribute {name!r}")
    mod_name, attr_name = target
    mod = importlib.import_module(mod_name)
    value = getattr(mod, attr_name)
    globals()[name] = value
    return value
