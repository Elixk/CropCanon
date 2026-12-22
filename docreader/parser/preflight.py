# SPDX-License-Identifier: MIT
"""Pre-parse quality preflight and post-parse text quality scanner.

Pure local CPU checks run before heavy PDF/DOCX parsing so corrupted downloads,
HTML interception pages masquerading as PDFs, single-page cover previews, and
CNKI proprietary CAJ/KDH/NH/TEB containers fail fast with structured error codes
instead of producing garbled chunks.

Local PDF/CAJ header and preview validation helpers are adapted from the MIT-
licensed scansci-pdf project (pdf_utils.py, caj.py, md_export.py); no network
or downloader logic is included. Span-level PUA thresholds follow a clean-room
implementation of quality-aware academic PDF filtering (pua_count >= 2 and
consecutive >= 2 or ratio >= 5%).
"""

from __future__ import annotations

from dataclasses import dataclass, field
import os
import re
import threading
import unicodedata
from typing import Any, Optional, Sequence

# Shared process-global re-entrant lock for pypdfium2 (pdfium C library is not thread-safe).
PDFIUM_LOCK = threading.RLock()

# Structured preflight error codes
ERR_CNKI_CAJ_UNSUPPORTED = "ERR_CNKI_CAJ_UNSUPPORTED"
ERR_PDF_INVALID_MAGIC = "ERR_PDF_INVALID_MAGIC"
ERR_PDF_TRUNCATED_EOF = "ERR_PDF_TRUNCATED_EOF"
ERR_PDF_SUSPECT_COVER_OR_EMPTY = "ERR_PDF_SUSPECT_COVER_OR_EMPTY"

_CAJ_MAGICS: tuple[bytes, ...] = (b"CAJ", b"KDH", b"NH", b"TEB")
_CAJ_EXTENSIONS: frozenset[str] = frozenset({"caj", "kdh", "nh", "teb"})
_PDF_MAGIC = b"%PDF-"
_PDF_EOF_MARKER = b"%%EOF"
_PDF_PAGE_OBJ_RE = re.compile(rb"/Type\s*/Page\b(?!s)")
_HTML_SNIFF_RE = re.compile(
    rb"^\s*(?:<!doctype\s+html\b|<html\b|<head\b|<body\b|<script\b|<\?xml\b)",
    re.IGNORECASE,
)


def _env_int(name: str, default: int) -> int:
    raw = os.environ.get(name)
    if raw is None or not str(raw).strip():
        return default
    try:
        return int(str(raw).strip())
    except ValueError:
        return default


def _env_float(name: str, default: float) -> float:
    raw = os.environ.get(name)
    if raw is None or not str(raw).strip():
        return default
    try:
        return float(str(raw).strip())
    except ValueError:
        return default


def _env_bool(name: str, default: bool) -> bool:
    raw = os.environ.get(name)
    if raw is None or not str(raw).strip():
        return default
    return str(raw).strip().lower() in {"1", "true", "yes", "y", "on"}


def _parse_bool(value: Any, default: bool) -> bool:
    if value is None:
        return default
    if isinstance(value, bool):
        return value
    s = str(value).strip().lower()
    if s in {"1", "true", "yes", "y", "on"}:
        return True
    if s in {"0", "false", "no", "n", "off"}:
        return False
    return default


def _parse_int(value: Any, default: int) -> int:
    if value is None:
        return default
    try:
        return int(str(value).strip())
    except (TypeError, ValueError):
        return default


def _parse_float(value: Any, default: float) -> float:
    if value is None:
        return default
    try:
        return float(str(value).strip())
    except (TypeError, ValueError):
        return default


@dataclass
class PreflightConfig:
    """Configurable thresholds for pre-parse and post-parse quality checks."""

    enabled: bool = field(
        default_factory=lambda: _env_bool("DOCREADER_PREFLIGHT_ENABLED", True)
    )
    min_pdf_bytes: int = field(
        default_factory=lambda: _env_int("DOCREADER_PREFLIGHT_MIN_PDF_BYTES", 50_000)
    )
    min_pdf_pages: int = field(
        default_factory=lambda: _env_int("DOCREADER_PREFLIGHT_MIN_PDF_PAGES", 2)
    )
    check_eof: bool = field(
        default_factory=lambda: _env_bool("DOCREADER_PREFLIGHT_CHECK_EOF", True)
    )
    reject_suspect_cover: bool = field(
        default_factory=lambda: _env_bool("DOCREADER_PREFLIGHT_REJECT_SUSPECT_COVER", True)
    )
    eof_tail_bytes: int = 2048
    max_replacement_ratio: float = field(
        default_factory=lambda: _env_float("DOCREADER_QUALITY_MAX_REPLACEMENT_RATIO", 0.02)
    )
    max_control_ratio: float = field(
        default_factory=lambda: _env_float("DOCREADER_QUALITY_MAX_CONTROL_RATIO", 0.01)
    )
    pua_min_count: int = 2
    pua_min_consecutive: int = 2
    pua_ratio_threshold: float = 0.05

    @classmethod
    def from_overrides(cls, overrides: Optional[dict[str, Any]] = None) -> "PreflightConfig":
        cfg = cls()
        if not overrides:
            return cfg
        if "preflight_enabled" in overrides:
            cfg.enabled = _parse_bool(overrides.get("preflight_enabled"), cfg.enabled)
        if "preflight_min_pdf_bytes" in overrides:
            cfg.min_pdf_bytes = _parse_int(overrides.get("preflight_min_pdf_bytes"), cfg.min_pdf_bytes)
        if "preflight_min_pdf_pages" in overrides:
            cfg.min_pdf_pages = _parse_int(overrides.get("preflight_min_pdf_pages"), cfg.min_pdf_pages)
        if "preflight_check_eof" in overrides:
            cfg.check_eof = _parse_bool(overrides.get("preflight_check_eof"), cfg.check_eof)
        if "preflight_reject_suspect_cover" in overrides:
            cfg.reject_suspect_cover = _parse_bool(
                overrides.get("preflight_reject_suspect_cover"), cfg.reject_suspect_cover
            )
        if "preflight_strict_cover" in overrides:
            cfg.reject_suspect_cover = _parse_bool(
                overrides.get("preflight_strict_cover"), cfg.reject_suspect_cover
            )
        if "quality_max_replacement_ratio" in overrides:
            cfg.max_replacement_ratio = _parse_float(
                overrides.get("quality_max_replacement_ratio"), cfg.max_replacement_ratio
            )
        if "quality_max_control_ratio" in overrides:
            cfg.max_control_ratio = _parse_float(
                overrides.get("quality_max_control_ratio"), cfg.max_control_ratio
            )
        return cfg


class PreflightError(ValueError):
    """Structured error raised when an uploaded file fails pre-parse validation."""

    def __init__(
        self,
        code: str,
        message: str,
        details: Optional[dict[str, Any]] = None,
    ):
        self.code = code
        self.message = message
        self.details = dict(details or {})
        super().__init__(f"[{code}] {message}")

    def to_dict(self) -> dict[str, Any]:
        return {
            "ok": False,
            "error_code": self.code,
            "message": self.message,
            "details": self.details,
        }


@dataclass
class PreflightReport:
    """Result of pre-parse CPU preflight checks."""

    ok: bool
    error_code: str = ""
    message: str = ""
    detected_format: str = ""
    size_bytes: int = 0
    page_count: Optional[int] = None
    details: dict[str, Any] = field(default_factory=dict)

    def to_dict(self) -> dict[str, Any]:
        return {
            "ok": self.ok,
            "error_code": self.error_code,
            "message": self.message,
            "detected_format": self.detected_format,
            "size_bytes": self.size_bytes,
            "page_count": self.page_count,
            "details": self.details,
        }


@dataclass
class PUAStats:
    """Private Use Area (U+E000-U+F8FF) scan metrics."""

    pua_count: int = 0
    max_consecutive: int = 0
    non_whitespace_chars: int = 0
    pua_ratio: float = 0.0
    is_garbled: bool = False


@dataclass
class TextQualityReport:
    """Post-parse text quality diagnostics."""

    total_chars: int
    non_whitespace_chars: int
    replacement_char_count: int
    replacement_char_ratio: float
    control_char_count: int
    control_char_ratio: float
    pua_count: int
    pua_max_consecutive: int
    pua_ratio: float
    pua_garbled: bool
    quality_score: float
    parse_risk: bool
    risk_reasons: list[str] = field(default_factory=list)

    def to_dict(self) -> dict[str, Any]:
        return {
            "total_chars": self.total_chars,
            "non_whitespace_chars": self.non_whitespace_chars,
            "replacement_char_count": self.replacement_char_count,
            "replacement_char_ratio": round(self.replacement_char_ratio, 6),
            "control_char_count": self.control_char_count,
            "control_char_ratio": round(self.control_char_ratio, 6),
            "pua_count": self.pua_count,
            "pua_max_consecutive": self.pua_max_consecutive,
            "pua_ratio": round(self.pua_ratio, 6),
            "pua_garbled": self.pua_garbled,
            "parse_quality_score": round(self.quality_score, 4),
            "parse_risk": self.parse_risk,
            "risk_reasons": list(self.risk_reasons),
        }


def detect_caj_magic(data: bytes) -> Optional[str]:
    """Return the matched CNKI CAJ-family magic header, or None."""
    if not data:
        return None
    head = data[:16]
    for magic in _CAJ_MAGICS:
        if head.startswith(magic):
            return magic.decode("ascii")
    return None


def is_caj_bytes(data: bytes) -> bool:
    """Whether bytes begin with a CNKI CAJ/KDH/NH/TEB container header."""
    return detect_caj_magic(data) is not None


def caj_conversion_guidance(file_name: str = "", magic: str = "") -> dict[str, Any]:
    """Structured Chinese/English conversion guidance for CNKI CAJ-family files."""
    detected = magic or "CAJ"
    return {
        "detected_format": detected,
        "file_name": file_name,
        "reason": f"检测到知网专用格式 ({detected}/CAJ/KDH/NH/TEB)，不可直接按 PDF 解析",
        "conversion_steps": [
            "方式一：在知网文献详情页优先点击“PDF下载”重新获取标准 PDF",
            "方式二：使用官方 CAJViewer 打开后选择“打印/另存为 PDF”再上传",
            "方式三：使用开源工具 caj2pdf 转换为标准 PDF 后重新入库",
        ],
    }


def looks_like_html_payload(data: bytes) -> bool:
    """Detect HTML/XML error or captcha pages masquerading as PDF downloads."""
    if not data:
        return False
    head = data[:512].lstrip(b"\xef\xbb\xbf \t\r\n")
    return bool(_HTML_SNIFF_RE.match(head))


def count_pdf_pages_fast(data: bytes) -> Optional[int]:
    """Count PDF pages using pypdfium2, PyMuPDF, or a lightweight regex fallback."""
    if not data or not data.startswith(_PDF_MAGIC):
        return None
    try:
        import pypdfium2 as pdfium  # type: ignore

        with PDFIUM_LOCK:
            doc = pdfium.PdfDocument(data)
            try:
                return len(doc)
            finally:
                close = getattr(doc, "close", None)
                if close:
                    close()
    except Exception:
        pass

    try:
        import fitz  # type: ignore

        with fitz.open(stream=data, filetype="pdf") as doc:
            return int(doc.page_count)
    except Exception:
        pass

    matches = _PDF_PAGE_OBJ_RE.findall(data[:2_000_000])
    return len(matches) if matches else None


def _probe_small_pdf_has_substantive_text(data: bytes, min_non_ws_chars: int = 32) -> tuple[bool, int]:
    """Check whether a structurally valid small PDF contains substantive readable text.

    Allows genuine compact single-page academic notes / receipts (e.g. <50 KB)
    to pass preflight while still rejecting blank pages, cover-only stubs, and
    broken objects.
    """
    try:
        import pypdfium2 as pdfium
    except Exception:
        return False, 0

    total_chars = 0
    with PDFIUM_LOCK:
        pdf = None
        try:
            pdf = pdfium.PdfDocument(data)
            if len(pdf) <= 0:
                return False, 0
            for idx in range(min(len(pdf), 3)):
                page = None
                textpage = None
                try:
                    page = pdf[idx]
                    textpage = page.get_textpage()
                    text = textpage.get_text_range() or ""
                    non_ws = sum(1 for ch in text if not ch.isspace())
                    total_chars += non_ws
                    if total_chars >= min_non_ws_chars:
                        return True, total_chars
                finally:
                    if textpage is not None:
                        try:
                            textpage.close()
                        except Exception:
                            pass
                    if page is not None:
                        try:
                            page.close()
                        except Exception:
                            pass
        except Exception:
            return False, total_chars
        finally:
            if pdf is not None:
                try:
                    pdf.close()
                except Exception:
                    pass
    return total_chars >= min_non_ws_chars, total_chars


def preflight_pdf(
    data: bytes,
    file_name: str = "",
    config: Optional[PreflightConfig] = None,
    *,
    raise_on_error: bool = True,
) -> PreflightReport:
    """Validate raw PDF bytes before invoking heavy PDF rendering or OCR."""
    cfg = config or PreflightConfig()
    size = len(data or b"")

    caj_magic = detect_caj_magic(data)
    if caj_magic is not None:
        guidance = caj_conversion_guidance(file_name=file_name, magic=caj_magic)
        err = PreflightError(
            ERR_CNKI_CAJ_UNSUPPORTED,
            f"检测到知网 {caj_magic} 格式文件（{file_name or 'unnamed'}），请先通过知网 PDF 下载、CAJViewer 另存为 PDF 或 caj2pdf 转码后再入库。",
            details=guidance,
        )
        if raise_on_error:
            raise err
        return PreflightReport(
            ok=False,
            error_code=err.code,
            message=err.message,
            detected_format=caj_magic.lower(),
            size_bytes=size,
            details=err.details,
        )

    if not data or not data.startswith(_PDF_MAGIC):
        is_html = looks_like_html_payload(data)
        detail = {
            "file_name": file_name,
            "size_bytes": size,
            "looks_like_html": is_html,
            "head_hex": (data[:16] if data else b"").hex(),
        }
        msg = (
            f"文件 {file_name or 'unnamed'} 缺少 %PDF- 魔数头（疑似网页拦截页或登录页 HTML），已拒绝入库。"
            if is_html
            else f"文件 {file_name or 'unnamed'} 缺少有效的 %PDF- 文件头，已拒绝入库。"
        )
        err = PreflightError(ERR_PDF_INVALID_MAGIC, msg, details=detail)
        if raise_on_error:
            raise err
        return PreflightReport(
            ok=False,
            error_code=err.code,
            message=err.message,
            detected_format="html" if is_html else "unknown",
            size_bytes=size,
            details=detail,
        )

    if cfg.check_eof:
        tail = data[-cfg.eof_tail_bytes :] if size > cfg.eof_tail_bytes else data
        if _PDF_EOF_MARKER not in tail:
            detail = {
                "file_name": file_name,
                "size_bytes": size,
                "eof_tail_checked": len(tail),
            }
            err = PreflightError(
                ERR_PDF_TRUNCATED_EOF,
                f"PDF 文件 {file_name or 'unnamed'} 缺少 %%EOF 尾部结束标记（下载截断或文件损坏），已拒绝入库。",
                details=detail,
            )
            if raise_on_error:
                raise err
            return PreflightReport(
                ok=False,
                error_code=err.code,
                message=err.message,
                detected_format="pdf_truncated",
                size_bytes=size,
                details=detail,
            )

    page_count = count_pdf_pages_fast(data)

    if cfg.reject_suspect_cover:
        too_small = cfg.min_pdf_bytes > 0 and size < cfg.min_pdf_bytes
        too_few_pages = (
            cfg.min_pdf_pages > 0
            and page_count is not None
            and page_count < cfg.min_pdf_pages
        )
        small_pdf_text_chars: Optional[int] = None
        if too_small and not too_few_pages:
            has_text, small_pdf_text_chars = _probe_small_pdf_has_substantive_text(data)
            if has_text:
                too_small = False
        if too_small or too_few_pages:
            reasons: list[str] = []
            if too_small:
                if small_pdf_text_chars is not None:
                    reasons.append(
                        f"size_bytes={size} < {cfg.min_pdf_bytes} and text_chars={small_pdf_text_chars}"
                    )
                else:
                    reasons.append(f"size_bytes={size} < {cfg.min_pdf_bytes}")
            if too_few_pages:
                reasons.append(f"page_count={page_count} < {cfg.min_pdf_pages}")
            detail = {
                "file_name": file_name,
                "size_bytes": size,
                "page_count": page_count,
                "min_pdf_bytes": cfg.min_pdf_bytes,
                "min_pdf_pages": cfg.min_pdf_pages,
                "reasons": reasons,
            }
            err = PreflightError(
                ERR_PDF_SUSPECT_COVER_OR_EMPTY,
                f"PDF 文件 {file_name or 'unnamed'} 疑似单页封面/预览页或空文档（{', '.join(reasons)}），已拦截入库。",
                details=detail,
            )
            if raise_on_error:
                raise err
            return PreflightReport(
                ok=False,
                error_code=err.code,
                message=err.message,
                detected_format="pdf_suspect_cover",
                size_bytes=size,
                page_count=page_count,
                details=detail,
            )

    return PreflightReport(
        ok=True,
        detected_format="pdf",
        size_bytes=size,
        page_count=page_count,
        details={"file_name": file_name, "size_bytes": size, "page_count": page_count},
    )


def preflight_file(
    data: bytes,
    file_name: str = "",
    file_type: str = "",
    config: Optional[PreflightConfig] = None,
    *,
    raise_on_error: bool = True,
) -> PreflightReport:
    """Entrypoint for pre-parse file validation across PDF and CNKI CAJ files."""
    cfg = config or PreflightConfig()
    size = len(data or b"")
    ext = (file_type or os.path.splitext(file_name or "")[1]).lower().lstrip(".")

    if not cfg.enabled:
        return PreflightReport(ok=True, detected_format=ext or "unknown", size_bytes=size)

    # Always intercept CNKI proprietary CAJ/KDH/NH/TEB containers regardless of extension.
    caj_magic = detect_caj_magic(data)
    if caj_magic is not None or ext in _CAJ_EXTENSIONS:
        detected = caj_magic or ext.upper() or "CAJ"
        guidance = caj_conversion_guidance(file_name=file_name, magic=detected)
        err = PreflightError(
            ERR_CNKI_CAJ_UNSUPPORTED,
            f"检测到知网 {detected} 专用格式（{file_name or 'unnamed'}），暂不支持直接解析；请通过知网 PDF 下载、CAJViewer 另存为 PDF 或 caj2pdf 转换后再入库。",
            details=guidance,
        )
        if raise_on_error:
            raise err
        return PreflightReport(
            ok=False,
            error_code=err.code,
            message=err.message,
            detected_format=detected.lower(),
            size_bytes=size,
            details=err.details,
        )

    if ext == "pdf":
        return preflight_pdf(data, file_name=file_name, config=cfg, raise_on_error=raise_on_error)

    return PreflightReport(ok=True, detected_format=ext or "unknown", size_bytes=size)


def is_pua_char(ch: str) -> bool:
    """Return whether a single character sits in Unicode BMP Private Use Area."""
    if not ch:
        return False
    cp = ord(ch)
    return 0xE000 <= cp <= 0xF8FF


def analyze_pua_text(
    text: str,
    *,
    pua_min_count: int = 2,
    pua_min_consecutive: int = 2,
    pua_ratio_threshold: float = 0.05,
) -> PUAStats:
    """Compute PUA character count, max consecutive PUA run, and ratio.

    Clean-room threshold rule: a span/page is flagged as PUA-garbled when
    ``pua_count >= pua_min_count`` AND (``max_consecutive >= pua_min_consecutive``
    OR ``pua_ratio >= pua_ratio_threshold``).
    """
    if not text:
        return PUAStats()

    pua_count = 0
    max_run = 0
    cur_run = 0
    non_ws = 0

    for ch in text:
        if not ch.isspace():
            non_ws += 1
        if is_pua_char(ch):
            pua_count += 1
            cur_run += 1
            if cur_run > max_run:
                max_run = cur_run
        else:
            cur_run = 0

    ratio = (pua_count / non_ws) if non_ws > 0 else 0.0
    is_garbled = pua_count >= pua_min_count and (
        max_run >= pua_min_consecutive or ratio >= pua_ratio_threshold
    )
    return PUAStats(
        pua_count=pua_count,
        max_consecutive=max_run,
        non_whitespace_chars=non_ws,
        pua_ratio=ratio,
        is_garbled=is_garbled,
    )


def analyze_pua_spans(
    spans: Sequence[str],
    *,
    pua_min_count: int = 2,
    pua_min_consecutive: int = 2,
    pua_ratio_threshold: float = 0.05,
) -> tuple[bool, PUAStats]:
    """Evaluate span-level PUA thresholds and aggregate across all spans."""
    any_span_garbled = False
    total_pua = 0
    max_run = 0
    total_non_ws = 0

    for span in spans:
        if not span:
            continue
        st = analyze_pua_text(
            span,
            pua_min_count=pua_min_count,
            pua_min_consecutive=pua_min_consecutive,
            pua_ratio_threshold=pua_ratio_threshold,
        )
        total_pua += st.pua_count
        total_non_ws += st.non_whitespace_chars
        if st.max_consecutive > max_run:
            max_run = st.max_consecutive
        # A single span escalates the page only when it shows consecutive PUA runs
        # (broken glyph encoding) or non-trivial PUA volume, not isolated 1-char
        # publisher icons (e.g. PNAS author ORCID glyphs) inside a clean page.
        if st.is_garbled and (
            st.max_consecutive >= pua_min_consecutive or st.pua_count >= 4
        ):
            any_span_garbled = True

    ratio = (total_pua / total_non_ws) if total_non_ws > 0 else 0.0
    agg_garbled = any_span_garbled or (
        total_pua >= pua_min_count
        and (max_run >= pua_min_consecutive or ratio >= pua_ratio_threshold)
    )
    return agg_garbled, PUAStats(
        pua_count=total_pua,
        max_consecutive=max_run,
        non_whitespace_chars=total_non_ws,
        pua_ratio=ratio,
        is_garbled=agg_garbled,
    )


def scan_text_quality(
    text: str,
    config: Optional[PreflightConfig] = None,
    *,
    spans: Optional[Sequence[str]] = None,
) -> TextQualityReport:
    """Scan parsed markdown/text for U+FFFD, control characters, and PUA noise."""
    cfg = config or PreflightConfig()
    total_chars = len(text or "")
    non_ws = 0
    replacement_count = 0
    control_count = 0

    for ch in text or "":
        if not ch.isspace():
            non_ws += 1
        if ch == "\ufffd":
            replacement_count += 1
        elif ch not in ("\n", "\r", "\t") and unicodedata.category(ch) == "Cc":
            control_count += 1

    denom = max(non_ws, 1)
    rep_ratio = replacement_count / denom if non_ws > 0 else 0.0
    ctrl_ratio = control_count / denom if non_ws > 0 else 0.0

    if spans:
        pua_garbled, pua_stats = analyze_pua_spans(
            spans,
            pua_min_count=cfg.pua_min_count,
            pua_min_consecutive=cfg.pua_min_consecutive,
            pua_ratio_threshold=cfg.pua_ratio_threshold,
        )
    else:
        pua_stats = analyze_pua_text(
            text or "",
            pua_min_count=cfg.pua_min_count,
            pua_min_consecutive=cfg.pua_min_consecutive,
            pua_ratio_threshold=cfg.pua_ratio_threshold,
        )
        pua_garbled = pua_stats.is_garbled

    risk_reasons: list[str] = []
    if replacement_count > 0 and rep_ratio >= cfg.max_replacement_ratio:
        risk_reasons.append(
            f"replacement_char_ratio_high:{replacement_count}/{non_ws}({rep_ratio:.3f})"
        )
    if control_count > 0 and ctrl_ratio >= cfg.max_control_ratio:
        risk_reasons.append(
            f"control_char_ratio_high:{control_count}/{non_ws}({ctrl_ratio:.3f})"
        )
    if pua_garbled:
        risk_reasons.append(
            f"pua_garbled:count={pua_stats.pua_count},run={pua_stats.max_consecutive},ratio={pua_stats.pua_ratio:.3f}"
        )

    # Smooth quality score in [0.0, 1.0]
    penalty = min(1.0, rep_ratio * 10.0 + ctrl_ratio * 10.0 + pua_stats.pua_ratio * 4.0)
    if pua_garbled and penalty < 0.35:
        penalty = 0.35
    score = max(0.0, min(1.0, 1.0 - penalty))

    return TextQualityReport(
        total_chars=total_chars,
        non_whitespace_chars=non_ws,
        replacement_char_count=replacement_count,
        replacement_char_ratio=rep_ratio,
        control_char_count=control_count,
        control_char_ratio=ctrl_ratio,
        pua_count=pua_stats.pua_count,
        pua_max_consecutive=pua_stats.max_consecutive,
        pua_ratio=pua_stats.pua_ratio,
        pua_garbled=pua_garbled,
        quality_score=score,
        parse_risk=bool(risk_reasons),
        risk_reasons=risk_reasons,
    )
