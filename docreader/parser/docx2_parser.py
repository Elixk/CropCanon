"""Enhanced DOCX parser with OMML->LaTeX, Symbol PUA normalization, and afchunk.mht fallback."""

from __future__ import annotations

import io
import logging
import zipfile
from typing import Any, Optional

from docreader.models.document import Document
from docreader.parser.base_parser import BaseParser
from docreader.parser.docx_parser import DocxParser
from docreader.parser.mhtml_parser import MHTMLParser
from docreader.parser.preflight import scan_text_quality
from docreader.parser.symbol_fonts import contains_symbol_pua, normalize_symbol_pua_text

try:
    from docreader.parser.markitdown_parser import MarkitdownParser
except ImportError:  # pragma: no cover - optional dependency
    MarkitdownParser = None  # type: ignore[assignment,misc]

logger = logging.getLogger(__name__)

_MIN_STANDARD_DOCX_CHARS = 20


def _inspect_docx_archive(content: bytes) -> dict[str, Any]:
    """Inspect a .docx ZIP payload for OMML, Symbol PUA, and embedded afchunk.mht."""
    info: dict[str, Any] = {
        "is_zip": False,
        "has_omml": False,
        "has_symbol_or_pua": False,
        "mht_entries": [],
    }
    if not content:
        return info
    try:
        with zipfile.ZipFile(io.BytesIO(content)) as zf:
            info["is_zip"] = True
            names = zf.namelist()
            mht_entries = [
                n
                for n in names
                if n.lower().endswith((".mht", ".mhtml"))
                or "afchunk" in n.lower()
            ]
            # Prefer word/afchunk*.mht before generic entries
            mht_entries.sort(
                key=lambda n: (0 if "afchunk" in n.lower() else 1, n.lower())
            )
            info["mht_entries"] = mht_entries

            if "word/document.xml" in names:
                xml_bytes = zf.read("word/document.xml")
                if b"oMath" in xml_bytes:
                    info["has_omml"] = True
                if (
                    b'w:sym' in xml_bytes
                    or b'Symbol' in xml_bytes
                    or contains_symbol_pua(xml_bytes.decode("utf-8", errors="ignore"))
                ):
                    info["has_symbol_or_pua"] = True
    except zipfile.BadZipFile:
        return info
    except Exception as exc:
        logger.debug("DOCX ZIP inspection skipped: %s", exc)
    return info


def extract_afchunk_mht(content: bytes, file_name: str = "") -> Optional[Document]:
    """Extract embedded ``afchunk.mht`` / MHTML alternative chunks from a DOCX archive."""
    try:
        with zipfile.ZipFile(io.BytesIO(content)) as zf:
            mht_names = [
                n
                for n in zf.namelist()
                if n.lower().endswith((".mht", ".mhtml"))
                or ("afchunk" in n.lower() and not n.endswith("/"))
            ]
            if not mht_names:
                return None
            mht_names.sort(
                key=lambda n: (0 if "afchunk" in n.lower() else 1, n.lower())
            )
            parts: list[str] = []
            images: dict[str, str] = {}
            for member in mht_names:
                raw = zf.read(member)
                if not raw.strip():
                    continue
                mht_parser = MHTMLParser(
                    file_name=file_name or member,
                    file_type="mhtml",
                )
                doc = mht_parser.parse_into_text(raw)
                text = normalize_symbol_pua_text((doc.content or "").strip())
                if text:
                    parts.append(text)
                if doc.images:
                    images.update(doc.images)
            combined = "\n\n".join(parts).strip()
            if not combined:
                return None
            return Document(
                content=combined,
                images=images,
                metadata={
                    "docx_fallback": "afchunk_mht",
                    "afchunk_entries": mht_names,
                },
            )
    except Exception as exc:
        logger.warning("Failed to extract afchunk.mht from %s: %s", file_name, exc)
        return None


class Docx2Parser(BaseParser):
    """DOCX parser supporting OMML->LaTeX, Symbol PUA normalization, and afchunk.mht fallback."""

    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self._init_kwargs = {
            k: v for k, v in kwargs.items() if k not in ("file_name", "file_type")
        }

    def _run_parser(self, parser_cls: type[BaseParser], content: bytes) -> Document:
        try:
            parser = parser_cls(
                file_name=self.file_name,
                file_type=self.file_type,
                **self._init_kwargs,
            )
            return parser.parse(content)
        except Exception as exc:
            logger.warning(
                "Docx2Parser sub-parser %s failed for %s: %s",
                parser_cls.__name__,
                self.file_name,
                exc,
            )
            return Document()

    def parse_into_text(self, content: bytes) -> Document:
        features = _inspect_docx_archive(content)
        prefer_xml_docx = bool(
            features.get("has_omml") or features.get("has_symbol_or_pua")
        )

        # When OMML equations or Symbol PUA glyphs are present, route directly
        # through DocxParser (which preserves OMML->LaTeX and Symbol fonts)
        # before MarkItDown, because MarkItDown drops OMML and leaves PUA raw.
        candidates: list[type[BaseParser]] = []
        if prefer_xml_docx:
            candidates.append(DocxParser)
            if MarkitdownParser is not None:
                candidates.append(MarkitdownParser)
        else:
            if MarkitdownParser is not None:
                candidates.append(MarkitdownParser)
            candidates.append(DocxParser)

        result = Document()
        for cls in candidates:
            doc = self._run_parser(cls, content)
            if doc and doc.content and doc.content.strip():
                result = doc
                break

        # Fallback: extract embedded afchunk.mht when standard DOCX body is empty/near-empty.
        if (
            len((result.content or "").strip()) < _MIN_STANDARD_DOCX_CHARS
            and features.get("mht_entries")
        ):
            mht_doc = extract_afchunk_mht(content, file_name=self.file_name)
            if mht_doc and mht_doc.content.strip():
                logger.info(
                    "Docx2Parser: recovered %d chars via afchunk.mht fallback for %s",
                    len(mht_doc.content),
                    self.file_name,
                )
                result = mht_doc

        # Final safety-net Symbol PUA normalization across all extracted text.
        if result.content:
            result.content = normalize_symbol_pua_text(result.content)

        quality = scan_text_quality(result.content or "")
        result.metadata = dict(result.metadata or {})
        result.metadata.update(
            {
                "has_omml": bool(features.get("has_omml")),
                "has_symbol_or_pua": bool(features.get("has_symbol_or_pua")),
                "parse_quality_score": round(quality.quality_score, 4),
                "parse_risk": quality.parse_risk,
                "risk_reasons": quality.risk_reasons,
            }
        )
        return result


if __name__ == "__main__":
    logging.basicConfig(level=logging.DEBUG)

    your_file = "/path/to/your/file.docx"
    parser = Docx2Parser(separators=[".", "?", "!", "。", "？", "！"])
    with open(your_file, "rb") as f:
        content = f.read()
        document = parser.parse(content)
        logger.info("docx content length=%d", len(document.content))
