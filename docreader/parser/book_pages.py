"""Multi-format e-book pagination, hybrid PDF inspection, and local RapidOCR."""

from __future__ import annotations

import base64
from html.parser import HTMLParser
import io
import json
import logging
import os
import posixpath
import re
import tempfile
import threading
import time
from typing import Any, Callable, Optional
from urllib.parse import unquote
from xml.etree import ElementTree
import zipfile
import zlib

from docreader.config import CONFIG
from docreader.models.document import Document
from docreader.parser.pdf_parser import (
    BLIND_PAGE_CLASSES,
    GRAPHIC_IMAGE_AREA_RATIO,
    LAYOUT_ORDERING,
    PAGE_CLASS_GRAPHIC,
    PAGE_CLASS_SCAN,
    _LOW_TEXT_IMAGE_RATIO,
    _close_pdfium_resource,
    _detect_garbled_page_text,
    _extract_layout_text,
    _extract_page_text,
    _normalize_image_quality,
    _page_has_filtered_text,
    _page_image_area_ratio,
    _plain_is_well_formed,
    _postprocess_pdf_text,
    _render_page_to_jpeg,
    _should_prefer_plain,
    classify_page_5way,
)
from docreader.parser.preflight import (
    ERR_CNKI_CAJ_UNSUPPORTED,
    PDFIUM_LOCK,
    PreflightConfig,
    PreflightError,
    analyze_pua_text,
    caj_conversion_guidance,
    detect_caj_magic,
    preflight_pdf,
    scan_text_quality,
)
from docreader.parser.symbol_fonts import normalize_symbol_pua_text

logger = logging.getLogger(__name__)

BOOK_PAGES_FILE_TYPE = "cropcanon-book-pages"
MAX_BOOK_BYTES = 64 << 20  # 64 MiB
DEFAULT_PAGE_CHARS = 2400
MAX_PAGES_PER_CALL = 1000
MAX_ATTACHED_IMAGES = 24
MAX_ATTACHED_IMAGE_BYTES = 2 << 20  # 2 MiB per page JPEG
MAX_TOTAL_ATTACHED_IMAGE_BYTES = 24 << 20  # 24 MiB total attached JPEGs
MAX_SUBSET_PDF_BYTES = 24 << 20  # 24 MiB max subset PDF

MAX_ZIP_ENTRIES = 4096
MAX_ZIP_ENTRY_UNCOMPRESSED_BYTES = 64 << 20  # 64 MiB per ZIP entry
MAX_ZIP_TOTAL_UNCOMPRESSED_BYTES = 256 << 20  # 256 MiB cumulative uncompressed
SAFE_DOM_PARSER_MAX_UNCOMPRESSED_BYTES = 64 << 20  # skip ebooklib/python-docx above 64 MiB
_ZIP_VERIFY_CHUNK_BYTES = 64 << 10  # 64 KiB streaming scratch buffer

RENDER_DPI = 150
RENDER_SCALE = RENDER_DPI / 72.0
RENDER_JPEG_QUALITY = _normalize_image_quality(85)
RENDER_MAX_EDGE = 2048
RENDER_BATCH_PAGES = 16

RAPIDOCR_MIN_CONFIDENCE = 0.72
RAPIDOCR_MIN_CHARS_IMAGE_HEAVY = 30

VALID_OCR_MODES = frozenset({"auto", "rapidocr", "paddleocr", "mineru", "vision", "off"})
VALID_RETURN_IMAGES_FOR = frozenset({"none", "escalated", "vision_all", "scanned"})

_OLE_COMPOUND_FILE_MAGIC = b"\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"
_CAJ_FORMATS = frozenset({"caj", "kdh", "nh", "teb"})
_KINDLE_FORMATS = frozenset({"mobi", "azw", "azw3", "kfx"})
_FORMAT_ALIASES = {
    "pdf": "pdf",
    "epub": "epub",
    "docx": "docx",
    "md": "md",
    "markdown": "md",
    "txt": "txt",
    "text": "txt",
}

_SENTENCE_SPLIT_RE = re.compile(r"(?<=[。！？；])\s*|(?<=[.!?…])\s+")
_POSITIVE_INT_RE = re.compile(r"[1-9][0-9]{0,8}")
_NON_NEG_INT_RE = re.compile(r"0|[1-9][0-9]{0,8}")
_CJK_END_PUNCT = frozenset("。！？；，、：")

_EPUB_BLOCK_TAGS = frozenset(
    {
        "p",
        "div",
        "br",
        "hr",
        "li",
        "ul",
        "ol",
        "dd",
        "dt",
        "blockquote",
        "pre",
        "section",
        "article",
        "aside",
        "header",
        "footer",
        "figure",
        "figcaption",
        "table",
        "tr",
        "td",
        "th",
        "h1",
        "h2",
        "h3",
        "h4",
        "h5",
        "h6",
    }
)
_EPUB_HIDDEN_TAGS = frozenset({"head", "title", "script", "style"})
_FONT_EXTS = (".ttf", ".otf", ".woff", ".woff2", ".eot")
_FONT_OBFUSCATION_ALGS = frozenset(
    {
        "http://www.idpf.org/2008/embedding",
        "http://ns.adobe.com/pdf/enc#rc",
    }
)
_WORD_NS = "{http://schemas.openxmlformats.org/wordprocessingml/2006/main}"

# RapidOCR instances carry mutable per-call flags; keep one lazily initialized
# engine per thread (mirroring image_preprocess.py).
_rapidocr_local = threading.local()

OCRResult = tuple[str, float] | dict[str, Any]
OCRRunner = Callable[[bytes], OCRResult]


def _xml_local_name(tag: str) -> str:
    return tag.rsplit("}", 1)[-1]


def _normalize_paragraphs(text: str) -> list[str]:
    normalized = text.replace("\r\n", "\n").replace("\r", "\n")
    return [part.strip() for part in re.split(r"\n\s*\n", normalized) if part.strip()]


def _split_oversized_sentence(sentence: str, size: int) -> list[str]:
    pieces: list[str] = []
    remaining = sentence.strip()
    while len(remaining) > size:
        cut = remaining.rfind(" ", 0, size + 1)
        if cut <= 0:
            for sep in ("，", "、", "：", ",", ";"):
                sep_idx = remaining.rfind(sep, 0, size + 1)
                if sep_idx > 0:
                    cut = sep_idx + 1
                    break
        if cut <= 0:
            cut = size
        head = remaining[:cut].rstrip()
        if head:
            pieces.append(head)
        remaining = remaining[cut:].lstrip()
    if remaining:
        pieces.append(remaining)
    return pieces


def _sentence_pieces(paragraph: str, size: int) -> list[str]:
    """Split a long paragraph into sentence-aligned pieces of at most ``size`` chars."""
    pieces: list[str] = []
    for sentence in _SENTENCE_SPLIT_RE.split(paragraph):
        sentence = sentence.strip()
        if not sentence:
            continue
        if len(sentence) <= size:
            pieces.append(sentence)
        else:
            pieces.extend(_split_oversized_sentence(sentence, size))
    return pieces


def split_into_pages(text: str, page_chars: int = DEFAULT_PAGE_CHARS) -> list[str]:
    """Deterministically paginate reflowable text around ``page_chars`` characters.

    Splits at paragraph breaks, or at CJK/Latin sentence boundaries inside
    oversized paragraphs, never mid-word unless a single token exceeds ``page_chars``.
    """
    if page_chars <= 0:
        raise ValueError("page_chars must be positive")
    pages: list[str] = []
    current = ""

    def append_piece(piece: str, joiner: str) -> None:
        nonlocal current
        if current and len(current) + len(joiner) + len(piece) > page_chars:
            pages.append(current)
            current = ""
        current = f"{current}{joiner}{piece}" if current else piece

    for paragraph in _normalize_paragraphs(text or ""):
        if len(paragraph) <= page_chars:
            append_piece(paragraph, "\n\n")
            continue
        for idx, piece in enumerate(_sentence_pieces(paragraph, page_chars)):
            if idx == 0:
                joiner = "\n\n"
            elif current and current[-1] in _CJK_END_PUNCT:
                joiner = ""
            else:
                joiner = " "
            append_piece(piece, joiner)

    if current:
        pages.append(current)
    return pages


class _EPUBHTMLTextExtractor(HTMLParser):
    """Extract clean block-separated plain text from an EPUB XHTML document."""

    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.parts: list[str] = []
        self.hidden_depth = 0

    def handle_starttag(self, tag: str, attrs: Any) -> None:
        lowered = tag.lower()
        if lowered in _EPUB_HIDDEN_TAGS:
            self.hidden_depth += 1
        elif lowered in _EPUB_BLOCK_TAGS:
            self.parts.append("\n\n")

    def handle_startendtag(self, tag: str, attrs: Any) -> None:
        if tag.lower() in _EPUB_BLOCK_TAGS:
            self.parts.append("\n\n")

    def handle_endtag(self, tag: str) -> None:
        lowered = tag.lower()
        if lowered in _EPUB_HIDDEN_TAGS:
            self.hidden_depth = max(0, self.hidden_depth - 1)
        elif lowered in _EPUB_BLOCK_TAGS:
            self.parts.append("\n\n")

    def handle_data(self, data: str) -> None:
        if not self.hidden_depth:
            self.parts.append(re.sub(r"\s+", " ", data))

    def text(self) -> str:
        return "\n\n".join(_normalize_paragraphs("".join(self.parts)))


def _html_bytes_to_text(raw_html: bytes | str) -> str:
    decoded = raw_html.decode("utf-8", errors="replace") if isinstance(raw_html, bytes) else raw_html
    extractor = _EPUBHTMLTextExtractor()
    extractor.feed(decoded)
    extractor.close()
    return extractor.text()


def _preflight_zip_archive(archive: zipfile.ZipFile, file_name: str, fmt_label: str) -> int:
    """Validate ZIP entry count, declared sizes, and actual inflated byte bounds."""
    infos = archive.infolist()
    label = file_name or fmt_label
    if len(infos) > MAX_ZIP_ENTRIES:
        raise ValueError(
            f"{label} ZIP entry count ({len(infos)}) exceeds safe uncompressed ZIP limit ({MAX_ZIP_ENTRIES})."
        )

    total_declared = 0
    for info in infos:
        if info.file_size > MAX_ZIP_ENTRY_UNCOMPRESSED_BYTES:
            raise ValueError(
                f"{label} entry {info.filename!r} exceeds safe uncompressed ZIP limit ({MAX_ZIP_ENTRY_UNCOMPRESSED_BYTES} bytes)."
            )
        total_declared += info.file_size
        if total_declared > MAX_ZIP_TOTAL_UNCOMPRESSED_BYTES:
            raise ValueError(
                f"{label} exceeds safe uncompressed ZIP limit ({MAX_ZIP_TOTAL_UNCOMPRESSED_BYTES} bytes)."
            )

    # Stream-check actual decompressed bytes to catch forged ZipInfo.file_size headers
    # using a fixed 64 KiB scratch buffer instead of loading entries into RAM.
    actual_total = 0
    for info in infos:
        if info.is_dir():
            continue
        entry_actual = 0
        try:
            with archive.open(info, "r") as stream:
                while True:
                    chunk = stream.read(_ZIP_VERIFY_CHUNK_BYTES)
                    if not chunk:
                        break
                    entry_actual += len(chunk)
                    actual_total += len(chunk)
                    if entry_actual > MAX_ZIP_ENTRY_UNCOMPRESSED_BYTES:
                        raise ValueError(
                            f"{label} entry {info.filename!r} exceeds safe uncompressed ZIP limit ({MAX_ZIP_ENTRY_UNCOMPRESSED_BYTES} bytes)."
                        )
                    if actual_total > MAX_ZIP_TOTAL_UNCOMPRESSED_BYTES:
                        raise ValueError(
                            f"{label} exceeds safe uncompressed ZIP limit ({MAX_ZIP_TOTAL_UNCOMPRESSED_BYTES} bytes)."
                        )
        except (zipfile.BadZipFile, zlib.error, EOFError, RuntimeError) as exc:
            raise ValueError(
                f"{label} entry {info.filename!r} is corrupted or uses unsupported/encrypted ZIP compression."
            ) from exc
    return actual_total


def _read_zip_entry_bounded(
    archive: zipfile.ZipFile,
    info_or_name: str | zipfile.ZipInfo,
    budget_tracker: list[int],
    file_name: str,
    max_entry_bytes: Optional[int] = None,
    max_total_bytes: Optional[int] = None,
) -> bytes:
    """Read one ZIP entry while enforcing per-entry and cumulative byte limits."""
    entry_limit = MAX_ZIP_ENTRY_UNCOMPRESSED_BYTES if max_entry_bytes is None else max_entry_bytes
    total_limit = MAX_ZIP_TOTAL_UNCOMPRESSED_BYTES if max_total_bytes is None else max_total_bytes
    remaining = total_limit - budget_tracker[0]
    if remaining < 0:
        raise ValueError(f"{file_name or 'archive'} exceeds safe uncompressed ZIP limit.")
    read_cap = min(entry_limit, remaining)
    try:
        with archive.open(info_or_name, "r") as stream:
            data = stream.read(read_cap + 1)
    except (zipfile.BadZipFile, zlib.error, EOFError, RuntimeError) as exc:
        entry_name = info_or_name.filename if isinstance(info_or_name, zipfile.ZipInfo) else info_or_name
        raise ValueError(
            f"{file_name or 'archive'} entry {entry_name!r} is corrupted or uses unsupported ZIP compression."
        ) from exc
    if len(data) > entry_limit:
        entry_name = info_or_name.filename if isinstance(info_or_name, zipfile.ZipInfo) else info_or_name
        raise ValueError(
            f"{file_name or 'archive'} entry {entry_name!r} exceeds safe uncompressed ZIP limit."
        )
    budget_tracker[0] += len(data)
    if budget_tracker[0] > total_limit:
        raise ValueError(f"{file_name or 'archive'} exceeds safe uncompressed ZIP limit.")
    return data


def _check_epub_drm(
    archive: zipfile.ZipFile,
    file_name: str,
    spine_html_paths: set[str],
    budget_tracker: list[int],
) -> None:
    names = set(archive.namelist())
    if "META-INF/encryption.xml" not in names:
        return
    try:
        enc_bytes = _read_zip_entry_bounded(
            archive, "META-INF/encryption.xml", budget_tracker, file_name
        )
        enc_root = ElementTree.fromstring(enc_bytes)
    except ElementTree.ParseError as exc:
        raise ValueError(
            f"{file_name or 'book.epub'} contains unreadable encryption metadata (DRM or corrupted container)."
        ) from exc

    encrypted_uris: set[str] = set()
    non_font_encryption = False
    for elem in enc_root.iter():
        if _xml_local_name(elem.tag) != "EncryptedData":
            continue
        alg = ""
        uri = ""
        for child in elem.iter():
            local = _xml_local_name(child.tag)
            if local == "EncryptionMethod":
                alg = (child.get("Algorithm") or "").strip().lower()
            elif local == "CipherReference":
                uri = unquote(child.get("URI") or "").lstrip("/")
        if uri:
            normalized_uri = posixpath.normpath(uri)
            encrypted_uris.add(normalized_uri)
            is_font = normalized_uri.lower().endswith(_FONT_EXTS)
            if not (is_font and alg in _FONT_OBFUSCATION_ALGS) and not is_font:
                non_font_encryption = True
        elif alg not in _FONT_OBFUSCATION_ALGS:
            non_font_encryption = True

    if (spine_html_paths & encrypted_uris) or non_font_encryption:
        raise ValueError(
            f"{file_name or 'book.epub'} is DRM-protected and cannot be read. Please upload a DRM-free EPUB."
        )


def _extract_epub_spine_zip(archive: zipfile.ZipFile, file_name: str) -> str:
    names = set(archive.namelist())
    chapters: list[str] = []
    spine_paths: list[str] = []
    budget_tracker = [0]
    if "META-INF/container.xml" in names:
        container_bytes = _read_zip_entry_bounded(
            archive, "META-INF/container.xml", budget_tracker, file_name
        )
        container = ElementTree.fromstring(container_bytes)
        opf_path = next(
            (
                elem.get("full-path")
                for elem in container.iter()
                if _xml_local_name(elem.tag) == "rootfile" and elem.get("full-path")
            ),
            None,
        )
        if opf_path and opf_path in names:
            opf_bytes = _read_zip_entry_bounded(archive, opf_path, budget_tracker, file_name)
            package = ElementTree.fromstring(opf_bytes)
            base = posixpath.dirname(opf_path)
            manifest = {
                elem.get("id"): elem
                for elem in package.iter()
                if _xml_local_name(elem.tag) == "item" and elem.get("id")
            }
            for itemref in package.iter():
                if _xml_local_name(itemref.tag) != "itemref":
                    continue
                if itemref.get("linear") == "no":
                    continue
                item = manifest.get(itemref.get("idref"))
                if item is None:
                    continue
                media_type = (item.get("media-type") or "").lower()
                if "html" not in media_type and not (item.get("href") or "").lower().endswith(
                    (".xhtml", ".html", ".htm")
                ):
                    continue
                href = unquote((item.get("href") or "").split("#", 1)[0])
                norm_path = posixpath.normpath(posixpath.join(base, href))
                if norm_path in names:
                    spine_paths.append(norm_path)

    _check_epub_drm(archive, file_name, set(spine_paths), budget_tracker)

    if not spine_paths:
        spine_paths = sorted(
            name for name in names if name.lower().endswith((".xhtml", ".html", ".htm"))
        )

    for path in spine_paths:
        chapter_bytes = _read_zip_entry_bounded(archive, path, budget_tracker, file_name)
        chapter_text = _html_bytes_to_text(chapter_bytes)
        if chapter_text:
            chapters.append(chapter_text)
    return "\n\n".join(chapters)


def _extract_epub_text(content: bytes, file_name: str) -> str:
    try:
        with zipfile.ZipFile(io.BytesIO(content)) as archive:
            total_uncompressed = _preflight_zip_archive(archive, file_name, "book.epub")
            # Always validate archive and reject DRM before attempting ebooklib.
            fallback_text = _extract_epub_spine_zip(archive, file_name)
    except zipfile.BadZipFile as exc:
        raise ValueError(f"{file_name or 'book.epub'} is not a valid EPUB archive.") from exc
    except ElementTree.ParseError as exc:
        raise ValueError(f"{file_name or 'book.epub'} has malformed EPUB XML metadata.") from exc

    if total_uncompressed > SAFE_DOM_PARSER_MAX_UNCOMPRESSED_BYTES:
        return fallback_text

    try:
        import ebooklib
        from ebooklib import epub
    except ImportError:
        return fallback_text

    tmp_path: Optional[str] = None
    try:
        with tempfile.NamedTemporaryFile(suffix=".epub", delete=False, mode="wb") as tmp:
            tmp.write(content)
            tmp_path = tmp.name
        try:
            book = epub.read_epub(tmp_path, options={"ignore_ncx": True})
        except TypeError:
            book = epub.read_epub(tmp_path)

        docs_by_id = {
            item.get_id(): item
            for item in book.get_items()
            if item.get_type() == ebooklib.ITEM_DOCUMENT
        }
        ordered_items = []
        seen_ids: set[str] = set()
        for idref, linear in getattr(book, "spine", []) or []:
            if str(linear).lower() == "no":
                continue
            item = docs_by_id.get(idref)
            if item is not None and idref not in seen_ids:
                ordered_items.append(item)
                seen_ids.add(idref)
        if not ordered_items:
            ordered_items = list(docs_by_id.values())

        chapters: list[str] = []
        for item in ordered_items:
            text = _html_bytes_to_text(item.get_content())
            if text:
                chapters.append(text)
        joined = "\n\n".join(chapters)
        return joined if joined.strip() else fallback_text
    except Exception as exc:
        logger.warning("ebooklib extraction failed for %s (%s); using ZIP+OPF fallback", file_name, exc)
        return fallback_text
    finally:
        if tmp_path and os.path.exists(tmp_path):
            try:
                os.unlink(tmp_path)
            except OSError:
                pass


def _docx_xml_paragraph_text(p_elem: ElementTree.Element) -> str:
    parts: list[str] = []
    for elem in p_elem.iter():
        if elem.tag == f"{_WORD_NS}t":
            parts.append(elem.text or "")
        elif elem.tag == f"{_WORD_NS}tab":
            parts.append("\t")
        elif elem.tag in (f"{_WORD_NS}br", f"{_WORD_NS}cr"):
            parts.append("\n")
    return normalize_symbol_pua_text("".join(parts)).strip()


def _extract_docx_text_zip_fallback(content: bytes, file_name: str) -> str:
    budget_tracker = [0]
    try:
        with zipfile.ZipFile(io.BytesIO(content)) as archive:
            _preflight_zip_archive(archive, file_name, "book.docx")
            xml_bytes = _read_zip_entry_bounded(
                archive, "word/document.xml", budget_tracker, file_name
            )
    except (zipfile.BadZipFile, KeyError) as exc:
        raise ValueError(f"{file_name or 'book.docx'} is not a valid DOCX document.") from exc

    try:
        root = ElementTree.fromstring(xml_bytes)
    except ElementTree.ParseError as exc:
        raise ValueError(f"{file_name or 'book.docx'} contains malformed document XML.") from exc

    body = root.find(f"{_WORD_NS}body")
    container = body if body is not None else root
    blocks: list[str] = []

    def walk_container(node: ElementTree.Element) -> None:
        for child in node:
            if child.tag == f"{_WORD_NS}p":
                txt = _docx_xml_paragraph_text(child)
                if txt:
                    blocks.append(txt)
            elif child.tag == f"{_WORD_NS}tbl":
                rows: list[str] = []
                for tr in child.findall(f"{_WORD_NS}tr"):
                    cells: list[str] = []
                    for tc in tr.findall(f"{_WORD_NS}tc"):
                        cell_parts = [
                            _docx_xml_paragraph_text(p)
                            for p in tc.iter(f"{_WORD_NS}p")
                        ]
                        cell_txt = " ".join(p for p in cell_parts if p)
                        if cell_txt:
                            cells.append(cell_txt)
                    if cells:
                        rows.append(" | ".join(cells))
                if rows:
                    blocks.append("\n".join(rows))
            elif child.tag in (f"{_WORD_NS}sdt", f"{_WORD_NS}customXml"):
                inner = child.find(f"{_WORD_NS}sdtContent")
                walk_container(inner if inner is not None else child)

    walk_container(container)
    return "\n\n".join(blocks)


def _extract_docx_text(content: bytes, file_name: str) -> str:
    try:
        with zipfile.ZipFile(io.BytesIO(content)) as archive:
            total_uncompressed = _preflight_zip_archive(archive, file_name, "book.docx")
            if "word/document.xml" not in archive.namelist():
                raise ValueError(f"{file_name or 'book.docx'} is missing word/document.xml.")
    except zipfile.BadZipFile as exc:
        raise ValueError(f"{file_name or 'book.docx'} is not a valid DOCX archive.") from exc

    if total_uncompressed > SAFE_DOM_PARSER_MAX_UNCOMPRESSED_BYTES:
        return _extract_docx_text_zip_fallback(content, file_name)

    try:
        from docx import Document as PythonDocxDocument
        from docreader.parser.docx_parser import _block_children, _paragraph_text, _W_P, _W_TBL

        doc = PythonDocxDocument(io.BytesIO(content))
        blocks: list[str] = []
        for elem, _direct in _block_children(doc.element.body):
            if elem.tag == _W_P:
                txt = normalize_symbol_pua_text(_paragraph_text(elem)).strip()
                if txt:
                    blocks.append(txt)
            elif elem.tag == _W_TBL:
                from docx.table import Table

                table = Table(elem, doc)
                rows: list[str] = []
                for row in table.rows:
                    cell_texts = [
                        normalize_symbol_pua_text(cell.text or "").strip().replace("\n", " ")
                        for cell in row.cells
                    ]
                    if any(cell_texts):
                        rows.append(" | ".join(c for c in cell_texts if c))
                if rows:
                    blocks.append("\n".join(rows))
        joined = "\n\n".join(blocks)
        if joined.strip():
            return joined
    except Exception as exc:
        logger.warning("python-docx extraction failed for %s (%s); using XML fallback", file_name, exc)

    return _extract_docx_text_zip_fallback(content, file_name)


def _decode_plain_book_text(content: bytes) -> str:
    try:
        text = content.decode("utf-8-sig")
    except UnicodeDecodeError:
        try:
            text = content.decode("gb18030")
        except UnicodeDecodeError:
            text = content.decode("cp1252", errors="replace")
    return text.replace("\r\n", "\n").replace("\r", "\n")


def _parse_int_override(
    overrides: dict[str, Any],
    key: str,
    default: int,
    *,
    allow_zero: bool,
) -> int:
    raw = overrides.get(key)
    if raw is None or str(raw).strip() == "":
        return default
    raw_str = str(raw).strip()
    pattern = _NON_NEG_INT_RE if allow_zero else _POSITIVE_INT_RE
    if not pattern.fullmatch(raw_str):
        kind = "non-negative" if allow_zero else "positive"
        raise ValueError(f"invalid {key}: expected {kind} integer, got {raw_str!r}")
    return int(raw_str)


def _parse_bool_override(overrides: dict[str, Any], key: str, default: bool = False) -> bool:
    raw = overrides.get(key)
    if raw is None or str(raw).strip() == "":
        return default
    if isinstance(raw, bool):
        return raw
    lowered = str(raw).strip().lower()
    if lowered in {"1", "true", "yes", "y", "on"}:
        return True
    if lowered in {"0", "false", "no", "n", "off"}:
        return False
    raise ValueError(f"invalid {key}: expected boolean string, got {raw!r}")


def _parse_subset_pages(raw: Any) -> Optional[list[int]]:
    if raw is None or str(raw).strip() == "":
        return None
    pages: list[int] = []
    seen: set[int] = set()
    for part in str(raw).split(","):
        token = part.strip()
        if not token:
            continue
        if not _POSITIVE_INT_RE.fullmatch(token):
            raise ValueError(f"invalid subset_pages entry {token!r}: must be positive integer")
        num = int(token)
        if num not in seen:
            seen.add(num)
            pages.append(num)
    return pages or None


def _resolve_source_format(
    content: bytes,
    file_name: str,
    raw_source_format: Any,
) -> str:
    override_fmt = str(raw_source_format or "").strip().lower().lstrip(".")
    ext = os.path.splitext(file_name or "")[1].lower().lstrip(".")

    caj_magic = detect_caj_magic(content)
    if caj_magic is not None or override_fmt in _CAJ_FORMATS or ext in _CAJ_FORMATS:
        detected = caj_magic or (override_fmt or ext or "CAJ").upper()
        guidance = caj_conversion_guidance(file_name=file_name, magic=detected)
        raise PreflightError(
            ERR_CNKI_CAJ_UNSUPPORTED,
            f"检测到知网 {detected} 专用格式（{file_name or 'unnamed'}），暂不支持直接解析；请通过知网 PDF 下载、CAJViewer 另存为 PDF 或 caj2pdf 转换后再入库。",
            details=guidance,
        )

    candidate = override_fmt or ext
    if candidate in _KINDLE_FORMATS:
        raise ValueError(
            f"Unsupported Kindle/MOBI format (.{candidate}). Convert DRM-free books to EPUB or PDF first (for example via Calibre), then upload the converted file."
        )
    if candidate == "doc":
        raise ValueError(
            "Unsupported legacy binary .doc format. Open the file in Word, WPS, or LibreOffice and save it as .docx before uploading."
        )

    if candidate:
        canonical = _FORMAT_ALIASES.get(candidate)
        if canonical is None:
            raise ValueError(
                f"Unsupported book format {candidate!r}; supported formats are: pdf, epub, docx, md, txt."
            )
        if canonical == "docx" and content.startswith(_OLE_COMPOUND_FILE_MAGIC):
            raise ValueError(
                "Legacy binary .doc payload (renamed to .docx) cannot be read directly. Save it as OOXML .docx first."
            )
        return canonical

    if content.startswith(b"%PDF-"):
        return "pdf"
    if content.startswith(_OLE_COMPOUND_FILE_MAGIC):
        raise ValueError(
            "Unsupported legacy binary .doc format. Open the file in Word or LibreOffice and save it as .docx."
        )
    raise ValueError(
        "Unable to determine book format; specify source_format or file extension (pdf, epub, docx, md, txt)."
    )


def _text_fails_quality_gate(text: str) -> bool:
    if not text or not text.strip():
        return False
    garbled, _reasons = _detect_garbled_page_text(text)
    if garbled:
        return True
    if analyze_pua_text(text).is_garbled:
        return True
    return scan_text_quality(text).parse_risk


def _compute_window(total_pages: int, start_page: int, max_pages: int) -> int:
    if total_pages <= 0:
        raise ValueError("document contains no readable pages")
    if start_page > total_pages:
        raise ValueError(
            f"start_page ({start_page}) exceeds total_pages ({total_pages})"
        )
    count = MAX_PAGES_PER_CALL if max_pages == 0 else min(max_pages, MAX_PAGES_PER_CALL)
    return min(total_pages, start_page + count - 1)


def _get_pdf_inspector_module() -> Any:
    import pdf_inspector  # type: ignore

    return pdf_inspector


def _get_thread_rapidocr() -> Any:
    engine = getattr(_rapidocr_local, "engine", None)
    if engine is None:
        from rapidocr import RapidOCR  # type: ignore

        try:
            engine = RapidOCR(
                params={
                    "EngineConfig.onnxruntime.intra_op_num_threads": CONFIG.preprocess_threads,
                    "EngineConfig.onnxruntime.inter_op_num_threads": 1,
                }
            )
        except TypeError:
            engine = RapidOCR()
        _rapidocr_local.engine = engine
    return engine


def _decode_image_for_ocr(image_bytes: bytes) -> Any:
    try:
        import cv2
        import numpy as np

        arr = np.frombuffer(image_bytes, np.uint8)
        decoded = cv2.imdecode(arr, cv2.IMREAD_COLOR)
        if decoded is not None:
            return decoded
    except Exception:
        pass

    from PIL import Image
    import numpy as np

    with Image.open(io.BytesIO(image_bytes)) as img:
        rgb = img.convert("RGB")
        return np.asarray(rgb)[:, :, ::-1].copy()


def _parse_rapidocr_output(res: Any) -> tuple[str, float]:
    if res is None:
        return "", 0.0
    if hasattr(res, "txts"):
        txts_raw = getattr(res, "txts", None)
        txts = (
            [str(t).strip() for t in txts_raw if str(t).strip()]
            if txts_raw is not None
            else []
        )
        scores_raw = getattr(res, "scores", None)
        scores = [float(s) for s in scores_raw] if scores_raw is not None else []
        if not txts:
            return "", 0.0
        mean_conf = sum(scores) / len(scores) if scores else 0.0
        return "\n".join(txts), max(0.0, min(1.0, mean_conf))

    items = res[0] if isinstance(res, tuple) and res else res
    if isinstance(items, list):
        lines: list[str] = []
        scores = []
        for entry in items:
            if isinstance(entry, (list, tuple)) and len(entry) >= 3:
                txt = str(entry[1]).strip()
                if txt:
                    lines.append(txt)
                    scores.append(float(entry[2]))
        if not lines:
            return "", 0.0
        mean_conf = sum(scores) / len(scores) if scores else 0.0
        return "\n".join(lines), max(0.0, min(1.0, mean_conf))
    return "", 0.0


def _default_rapidocr_runner(image_bytes: bytes) -> tuple[str, float]:
    engine = _get_thread_rapidocr()
    img = _decode_image_for_ocr(image_bytes)
    try:
        res = engine(img, use_cls=True)
    except TypeError:
        res = engine(img)
    return _parse_rapidocr_output(res)


def _normalize_ocr_result(raw_result: OCRResult) -> tuple[str, float]:
    if isinstance(raw_result, dict):
        text = str(raw_result.get("text") or "")
        conf = float(raw_result.get("confidence") or 0.0)
        return text, max(0.0, min(1.0, conf))
    text, conf = raw_result
    return str(text or ""), max(0.0, min(1.0, float(conf or 0.0)))


def _fit_jpeg_budget(page: Any, max_bytes: int = MAX_ATTACHED_IMAGE_BYTES) -> bytes:
    jpeg = _render_page_to_jpeg(page, RENDER_SCALE, RENDER_JPEG_QUALITY, RENDER_MAX_EDGE)
    if len(jpeg) <= max_bytes:
        return jpeg
    for quality in (70, 55):
        jpeg = _render_page_to_jpeg(page, RENDER_SCALE, quality, RENDER_MAX_EDGE)
        if len(jpeg) <= max_bytes:
            return jpeg
    return _render_page_to_jpeg(page, RENDER_SCALE, 55, min(RENDER_MAX_EDGE, 1440))


def _render_pages_batch(
    content: bytes, page_numbers: list[int]
) -> tuple[dict[int, bytes], dict[int, bool]]:
    """Render specific 1-indexed PDF pages at 150 DPI under ``PDFIUM_LOCK``."""
    import pypdfium2 as pdfium
    import pypdfium2.raw as pdfium_r

    rendered: dict[int, bytes] = {}
    image_heavy: dict[int, bool] = {}
    if not page_numbers:
        return rendered, image_heavy

    with PDFIUM_LOCK:
        pdf = pdfium.PdfDocument(content)
        try:
            for pno in page_numbers:
                page = pdf[pno - 1]
                try:
                    ratio = _page_image_area_ratio(page, pdfium_r)
                    image_heavy[pno] = ratio >= GRAPHIC_IMAGE_AREA_RATIO
                    rendered[pno] = _fit_jpeg_budget(page)
                finally:
                    _close_pdfium_resource(page)
        finally:
            _close_pdfium_resource(pdf)
    return rendered, image_heavy


def _inspect_pdf_with_pdf_inspector(
    content: bytes,
    start_page: int,
    max_pages: int,
    ocr_mode: str,
    return_images_for: str,
) -> Optional[dict[str, Any]]:
    try:
        inspector = _get_pdf_inspector_module()
    except ImportError:
        return None

    try:
        det = inspector.detect_pdf_bytes(content)
        total_pages = int(getattr(det, "page_count", 0) or 0)
    except Exception as exc:
        logger.warning("pdf_inspector.detect_pdf_bytes failed (%s); falling back to pypdfium2", exc)
        return None

    end_page = _compute_window(total_pages, start_page, max_pages)
    target_pages = list(range(start_page, end_page + 1))

    if ocr_mode == "vision" and return_images_for == "vision_all":
        return {
            "inspector_engine": "pdf_inspector",
            "total_pages": total_pages,
            "end_page": end_page,
            "states": {
                p: {"kind": "needs_ocr", "text": "", "image_heavy": True}
                for p in target_pages
            },
        }

    needs_ocr_set = {int(p) for p in (getattr(det, "pages_needing_ocr", None) or [])}
    reasons_by_page = {
        int(getattr(item, "page", 0)): [str(r).lower() for r in (getattr(item, "reasons", None) or [])]
        for item in (getattr(det, "ocr_reasons_by_page", None) or [])
    }

    native_candidates = [p for p in target_pages if p not in needs_ocr_set]
    extracted_native: dict[int, tuple[str, bool]] = {}
    if native_candidates:
        try:
            if hasattr(inspector, "extract_pages_markdown_bytes"):
                res = inspector.extract_pages_markdown_bytes(
                    content, pages=[p - 1 for p in native_candidates]
                )
                for p_num in (getattr(res, "pages_needing_ocr", None) or []):
                    needs_ocr_set.add(int(p_num))
                for item in (getattr(res, "pages", None) or []):
                    p_num = int(item.page) + 1
                    extracted_native[p_num] = (
                        str(getattr(item, "markdown", "") or ""),
                        bool(getattr(item, "needs_ocr", False)),
                    )
            elif hasattr(inspector, "process_pdf_bytes"):
                for p_num in native_candidates:
                    proc = inspector.process_pdf_bytes(content, pages=[p_num])
                    flag_ocr = bool(getattr(proc, "has_encoding_issues", False)) or (
                        p_num in (getattr(proc, "pages_needing_ocr", None) or [])
                    )
                    extracted_native[p_num] = (
                        str(getattr(proc, "markdown", "") or ""),
                        flag_ocr,
                    )
            else:
                return None
        except Exception as exc:
            logger.warning("pdf_inspector extraction failed (%s); falling back to pypdfium2", exc)
            return None

    states: dict[int, dict[str, Any]] = {}
    for pno in target_pages:
        if pno in needs_ocr_set:
            reasons = reasons_by_page.get(pno, [])
            is_encoding_only = bool(reasons) and all("encoding" in r or "cmap" in r for r in reasons)
            states[pno] = {
                "kind": "needs_ocr",
                "text": "",
                "image_heavy": not is_encoding_only,
            }
            continue

        raw_md, page_flag_ocr = extracted_native.get(pno, ("", False))
        cleaned = _postprocess_pdf_text(raw_md).strip()
        if page_flag_ocr or _text_fails_quality_gate(cleaned):
            states[pno] = {"kind": "needs_ocr", "text": "", "image_heavy": False}
        elif not cleaned:
            states[pno] = {"kind": "empty", "text": "", "image_heavy": False}
        else:
            states[pno] = {"kind": "native_text", "text": cleaned, "image_heavy": False}

    return {
        "inspector_engine": "pdf_inspector",
        "total_pages": total_pages,
        "end_page": end_page,
        "states": states,
    }


def _extract_native_page_text_pypdfium(page: Any, raw: Any, plain: str) -> str:
    if LAYOUT_ORDERING:
        if _plain_is_well_formed(plain) and not _page_has_filtered_text(page, raw):
            text = plain
        else:
            layout, filtered_text, table_hint = _extract_layout_text(
                page, raw, return_metadata=True
            )
            if filtered_text:
                text = layout
            elif layout and not _should_prefer_plain(
                plain, layout, allow_structured_rows=table_hint
            ):
                text = layout
            else:
                text = plain
    else:
        text = plain
    return _postprocess_pdf_text(text).strip()


def _inspect_pdf_with_pypdfium(
    content: bytes,
    start_page: int,
    max_pages: int,
    ocr_mode: str,
    return_images_for: str,
) -> dict[str, Any]:
    import pypdfium2 as pdfium
    import pypdfium2.raw as pdfium_r

    states: dict[int, dict[str, Any]] = {}
    with PDFIUM_LOCK:
        pdf = pdfium.PdfDocument(content)
        try:
            total_pages = len(pdf)
            end_page = _compute_window(total_pages, start_page, max_pages)
            for pno in range(start_page, end_page + 1):
                if ocr_mode == "vision" and return_images_for == "vision_all":
                    states[pno] = {"kind": "needs_ocr", "text": "", "image_heavy": True}
                    continue
                page = pdf[pno - 1]
                try:
                    plain = _extract_page_text(page)
                    ratio = _page_image_area_ratio(page, pdfium_r)
                    initial_route, _ = classify_page_5way(
                        ratio,
                        len(plain.strip()),
                        text=plain,
                        spans=plain.splitlines(),
                    )
                    is_img_heavy = ratio >= GRAPHIC_IMAGE_AREA_RATIO or initial_route in (
                        PAGE_CLASS_SCAN,
                        PAGE_CLASS_GRAPHIC,
                    )
                    if initial_route in BLIND_PAGE_CLASSES:
                        states[pno] = {
                            "kind": "needs_ocr",
                            "text": "",
                            "image_heavy": is_img_heavy,
                        }
                        continue
                    if not plain.strip() and ratio < _LOW_TEXT_IMAGE_RATIO:
                        states[pno] = {"kind": "empty", "text": "", "image_heavy": False}
                        continue

                    text = _extract_native_page_text_pypdfium(page, pdfium_r, plain)
                    if _text_fails_quality_gate(text):
                        states[pno] = {
                            "kind": "needs_ocr",
                            "text": "",
                            "image_heavy": is_img_heavy,
                        }
                    elif not text:
                        states[pno] = {
                            "kind": "needs_ocr" if ratio >= _LOW_TEXT_IMAGE_RATIO else "empty",
                            "text": "",
                            "image_heavy": is_img_heavy,
                        }
                    else:
                        states[pno] = {"kind": "native_text", "text": text, "image_heavy": False}
                finally:
                    _close_pdfium_resource(page)
        finally:
            _close_pdfium_resource(pdf)

    return {
        "inspector_engine": "pypdfium2",
        "total_pages": total_pages,
        "end_page": end_page,
        "states": states,
    }


def _should_escalate_rapidocr(text: str, confidence: float, is_image_heavy: bool) -> bool:
    stripped = (text or "").strip()
    if not stripped:
        return True
    if confidence < RAPIDOCR_MIN_CONFIDENCE:
        return True
    non_ws_chars = sum(1 for ch in stripped if not ch.isspace())
    if is_image_heavy and non_ws_chars < RAPIDOCR_MIN_CHARS_IMAGE_HEAVY:
        return True
    if _text_fails_quality_gate(stripped):
        return True
    return False


def _build_pdf_subset_b64(
    content: bytes,
    target_pages: list[int],
    total_pages: int,
) -> Optional[str]:
    if not target_pages:
        return None
    for pno in target_pages:
        if pno < 1 or pno > total_pages:
            raise ValueError(
                f"subset page {pno} is out of range for {total_pages}-page PDF"
            )
    from pypdf import PdfReader, PdfWriter

    reader = PdfReader(io.BytesIO(content))
    writer = PdfWriter()
    for pno in target_pages:
        writer.add_page(reader.pages[pno - 1])
    buf = io.BytesIO()
    writer.write(buf)
    subset_bytes = buf.getvalue()
    if not subset_bytes or len(subset_bytes) > MAX_SUBSET_PDF_BYTES:
        if len(subset_bytes) > MAX_SUBSET_PDF_BYTES:
            logger.warning(
                "Skipping subset.pdf attachment: size %d bytes exceeds 24 MiB cap",
                len(subset_bytes),
            )
        return None
    return base64.b64encode(subset_bytes).decode("ascii")


def _build_reflowable_document(
    content: bytes,
    fmt: str,
    file_name: str,
    start_page: int,
    max_pages: int,
    elapsed_start: float,
) -> Document:
    if fmt == "epub":
        raw_text = _extract_epub_text(content, file_name)
    elif fmt == "docx":
        raw_text = _extract_docx_text(content, file_name)
    else:
        raw_text = _decode_plain_book_text(content)

    all_pages = split_into_pages(raw_text, DEFAULT_PAGE_CHARS)
    total_pages = len(all_pages)
    end_page = _compute_window(total_pages, start_page, max_pages)

    page_entries = [
        {
            "page_number": pno,
            "text": all_pages[pno - 1],
            "route": "reflowable",
            "confidence": 1.0,
            "needs_hosted_escalation": False,
            "image_key": "",
        }
        for pno in range(start_page, end_page + 1)
    ]
    elapsed_ms = int((time.monotonic() - elapsed_start) * 1000)
    payload = {
        "source_format": fmt,
        "total_pages": total_pages,
        "start_page": start_page,
        "end_page": end_page,
        "inspector_engine": "reflowable",
        "ocr_engine": "none",
        "pages": page_entries,
        "stats": {
            "native_text_pages": len(page_entries),
            "local_ocr_pages": 0,
            "escalated_pages": 0,
            "empty_pages": 0,
            "elapsed_ms": elapsed_ms,
        },
    }
    return Document(
        content=json.dumps(payload, ensure_ascii=False),
        images={},
        metadata={
            "cropcanon_book_pages": "true",
            "source_format": fmt,
            "total_pages": total_pages,
            "inspector_engine": "reflowable",
            "ocr_engine": "none",
        },
    )


def _evaluate_pdf_page(
    pno: int,
    state: dict[str, Any],
    ocr_mode: str,
    vision_all: bool,
    effective_img_policy: str,
    rendered_jpeg: bytes,
    ocr_runner: OCRRunner,
) -> tuple[str, str, float, bool, bool]:
    """Resolve text, route, confidence, escalation flag, and RapidOCR availability."""
    kind = state["kind"]
    if vision_all or (ocr_mode == "vision" and kind == "needs_ocr"):
        return "", "pending_vlm", 0.0, True, False
    if kind == "empty":
        return "", "empty_skipped", 0.0, False, False
    if kind == "native_text":
        return state["text"], "native_text", 1.0, False, False

    if ocr_mode == "off":
        return "", "empty_skipped", 0.0, False, False
    if ocr_mode == "mineru":
        return "", "pending_mineru", 0.0, True, False

    rapidocr_unavailable = False
    try:
        ocr_text, ocr_conf = _normalize_ocr_result(ocr_runner(rendered_jpeg))
    except ImportError as exc:
        if ocr_mode == "rapidocr":
            raise RuntimeError("RapidOCR is unavailable in this docreader environment") from exc
        rapidocr_unavailable = True
        ocr_text, ocr_conf = "", 0.0
    except Exception as exc:
        if ocr_mode == "rapidocr":
            raise
        logger.warning("RapidOCR failed on page %d (%s); escalating", pno, exc)
        ocr_text, ocr_conf = "", 0.0

    text = ocr_text.strip()
    confidence = round(ocr_conf, 4)
    if ocr_mode == "rapidocr":
        return text, "local_ocr", confidence, False, rapidocr_unavailable
    if ocr_mode == "paddleocr":
        if effective_img_policy in ("escalated", "scanned", "vision_all"):
            return text, "pending_paddleocr", confidence, True, rapidocr_unavailable
        return text, "local_ocr", confidence, False, rapidocr_unavailable

    if _should_escalate_rapidocr(text, ocr_conf, bool(state["image_heavy"])):
        return text, "local_ocr_escalated", confidence, True, rapidocr_unavailable
    return text, "local_ocr", confidence, False, rapidocr_unavailable


def _process_pdf_book(
    content: bytes,
    file_name: str,
    ocr_mode: str,
    start_page: int,
    max_pages: int,
    return_images_for: str,
    return_pdf_subset: bool,
    subset_pages: Optional[list[int]],
    ocr_runner: Optional[OCRRunner],
    elapsed_start: float,
) -> Document:
    preflight_pdf(
        content,
        file_name=file_name,
        config=PreflightConfig(enabled=True, check_eof=True, reject_suspect_cover=False),
        raise_on_error=True,
    )

    inspection = _inspect_pdf_with_pdf_inspector(
        content, start_page, max_pages, ocr_mode, return_images_for
    )
    if inspection is None:
        inspection = _inspect_pdf_with_pypdfium(
            content, start_page, max_pages, ocr_mode, return_images_for
        )

    inspector_engine: str = inspection["inspector_engine"]
    total_pages: int = inspection["total_pages"]
    end_page: int = inspection["end_page"]
    states: dict[int, dict[str, Any]] = inspection["states"]
    target_pages = list(range(start_page, end_page + 1))

    run_local_ocr = ocr_mode in ("auto", "rapidocr", "paddleocr")
    vision_all = ocr_mode == "vision" and return_images_for == "vision_all"
    effective_img_policy = return_images_for
    if ocr_mode == "vision" and effective_img_policy == "none":
        effective_img_policy = "escalated"

    pages_needing_render: list[int] = []
    attach_candidates = 0
    for pno in target_pages:
        is_needs_ocr = states[pno]["kind"] == "needs_ocr"
        need_for_ocr = run_local_ocr and is_needs_ocr
        need_for_attach = effective_img_policy == "vision_all" or (
            effective_img_policy in ("escalated", "scanned") and is_needs_ocr
        )
        if need_for_ocr:
            pages_needing_render.append(pno)
            if need_for_attach:
                attach_candidates += 1
        elif need_for_attach and attach_candidates < MAX_ATTACHED_IMAGES:
            pages_needing_render.append(pno)
            attach_candidates += 1

    rendered_jpegs: dict[int, bytes] = {}
    if pages_needing_render:
        for batch_start in range(0, len(pages_needing_render), RENDER_BATCH_PAGES):
            batch_pages = pages_needing_render[batch_start : batch_start + RENDER_BATCH_PAGES]
            batch_jpegs, batch_img_heavy = _render_pages_batch(content, batch_pages)
            rendered_jpegs.update(batch_jpegs)
            for pno, heavy in batch_img_heavy.items():
                states[pno]["image_heavy"] = heavy

    active_ocr_runner = ocr_runner or _default_rapidocr_runner
    rapidocr_unavailable = False

    attached_images: dict[str, str] = {}
    attached_count = 0
    total_attached_bytes = 0
    page_entries: list[dict[str, Any]] = []
    stats = {
        "native_text_pages": 0,
        "local_ocr_pages": 0,
        "escalated_pages": 0,
        "empty_pages": 0,
    }

    for pno in target_pages:
        st = states[pno]
        text, route, confidence, needs_escalation, ocr_missing = _evaluate_pdf_page(
            pno,
            st,
            ocr_mode,
            vision_all,
            effective_img_policy,
            rendered_jpegs.get(pno, b""),
            active_ocr_runner,
        )
        if ocr_missing:
            rapidocr_unavailable = True

        should_attach = (
            effective_img_policy == "vision_all"
            or (effective_img_policy == "escalated" and needs_escalation)
            or (effective_img_policy == "scanned" and (st["kind"] == "needs_ocr" or needs_escalation))
        )

        image_key = ""
        if should_attach and pno in rendered_jpegs:
            raw_jpeg = rendered_jpegs[pno]
            if (
                attached_count < MAX_ATTACHED_IMAGES
                and 0 < len(raw_jpeg) <= MAX_ATTACHED_IMAGE_BYTES
                and total_attached_bytes + len(raw_jpeg) <= MAX_TOTAL_ATTACHED_IMAGE_BYTES
            ):
                key = f"book_page_{pno}.jpg"
                attached_images[key] = base64.b64encode(raw_jpeg).decode("ascii")
                attached_count += 1
                total_attached_bytes += len(raw_jpeg)
                image_key = key

        rendered_jpegs.pop(pno, None)

        if needs_escalation:
            stats["escalated_pages"] += 1
        elif route == "native_text":
            stats["native_text_pages"] += 1
        elif route == "local_ocr":
            stats["local_ocr_pages"] += 1
        else:
            stats["empty_pages"] += 1

        page_entries.append(
            {
                "page_number": pno,
                "text": text,
                "route": route,
                "confidence": confidence,
                "needs_hosted_escalation": needs_escalation,
                "image_key": image_key,
            }
        )

    if return_pdf_subset:
        subset_target = subset_pages if subset_pages is not None else target_pages
        subset_b64 = _build_pdf_subset_b64(content, subset_target, total_pages)
        if subset_b64:
            attached_images["subset.pdf"] = subset_b64

    if ocr_mode == "off":
        ocr_engine = "none"
    elif ocr_mode == "mineru":
        ocr_engine = "pending_mineru"
    elif ocr_mode == "vision":
        ocr_engine = "pending_vlm"
    elif rapidocr_unavailable:
        ocr_engine = "rapidocr_unavailable"
    else:
        ocr_engine = "rapidocr_ppocr"

    elapsed_ms = int((time.monotonic() - elapsed_start) * 1000)
    stats["elapsed_ms"] = elapsed_ms

    payload = {
        "source_format": "pdf",
        "total_pages": total_pages,
        "start_page": start_page,
        "end_page": end_page,
        "inspector_engine": inspector_engine,
        "ocr_engine": ocr_engine,
        "pages": page_entries,
        "stats": stats,
    }
    return Document(
        content=json.dumps(payload, ensure_ascii=False),
        images=attached_images,
        metadata={
            "cropcanon_book_pages": "true",
            "source_format": "pdf",
            "total_pages": total_pages,
            "inspector_engine": inspector_engine,
            "ocr_engine": ocr_engine,
        },
    )


def parse_book_pages(
    content: bytes,
    file_name: str = "",
    overrides: Optional[dict[str, Any]] = None,
    *,
    ocr_runner: Optional[OCRRunner] = None,
) -> Document:
    """Inspect, paginate, and selectively local-OCR a multi-format e-book."""
    elapsed_start = time.monotonic()
    cfg = overrides or {}

    if not content:
        raise ValueError("book content must not be empty")
    if len(content) > MAX_BOOK_BYTES:
        raise ValueError("book content exceeds 64 MiB limit")

    fmt = _resolve_source_format(content, file_name, cfg.get("source_format"))

    ocr_mode = str(cfg.get("ocr_mode") or "auto").strip().lower()
    if ocr_mode not in VALID_OCR_MODES:
        raise ValueError(
            f"invalid ocr_mode {ocr_mode!r}; expected one of {sorted(VALID_OCR_MODES)}"
        )

    start_page = _parse_int_override(cfg, "start_page", 1, allow_zero=False)
    max_pages = _parse_int_override(cfg, "max_pages", 0, allow_zero=True)

    return_images_for = str(cfg.get("return_images_for") or "none").strip().lower()
    if return_images_for not in VALID_RETURN_IMAGES_FOR:
        raise ValueError(
            f"invalid return_images_for {return_images_for!r}; expected one of {sorted(VALID_RETURN_IMAGES_FOR)}"
        )

    return_pdf_subset = _parse_bool_override(cfg, "return_pdf_subset", default=False)
    subset_pages = _parse_subset_pages(cfg.get("subset_pages"))

    if fmt == "pdf":
        return _process_pdf_book(
            content,
            file_name,
            ocr_mode,
            start_page,
            max_pages,
            return_images_for,
            return_pdf_subset,
            subset_pages,
            ocr_runner,
            elapsed_start,
        )

    return _build_reflowable_document(
        content,
        fmt,
        file_name,
        start_page,
        max_pages,
        elapsed_start,
    )
