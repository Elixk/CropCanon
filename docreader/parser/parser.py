import logging
from typing import Any, Optional

from docreader.models.document import Document
from docreader.parser.book_pages import BOOK_PAGES_FILE_TYPE, parse_book_pages
from docreader.parser.pdf_page_inspection import PDF_PAGE_FILE_TYPE, inspect_pdf_page
from docreader.parser.preflight import (
    PreflightConfig,
    detect_caj_magic,
    preflight_file,
)
from docreader.parser.registry import ParserEngineRegistry, registry
from docreader.parser.stream import ParsedDocumentStream

try:
    from docreader.parser.web_parser import WebParser
except ImportError:  # pragma: no cover - optional dependency
    WebParser = None  # type: ignore[assignment,misc]

logger = logging.getLogger(__name__)


# OLE Compound File magic used by legacy binary Microsoft Office files.
# Some WPS/Word documents keep this payload while being renamed to .docx.
_OLE_COMPOUND_FILE_MAGIC = b"\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"


def detect_effective_file_type(file_type: str, content: bytes) -> str:
    """Return the parser file type after checking trustworthy file magic.

    OOXML ``.docx`` files are ZIP containers, while legacy ``.doc`` files
    use the OLE Compound File format.  Word and WPS tolerate a legacy file
    renamed to ``.docx``, so route that well-known mismatch through the DOC
    parser instead of feeding binary OLE data to the DOCX parser.
    """
    normalized = file_type.lower().lstrip(".")
    if normalized == "docx" and content.startswith(_OLE_COMPOUND_FILE_MAGIC):
        logger.warning(
            "Detected legacy DOC content with a DOCX extension; using DOC parser"
        )
        return "doc"
    return normalized


class Parser:
    """Document parser facade (lightweight version).

    Converts files/URLs to markdown + image references.
    No chunking, no storage, no OCR, no VLM.
    """

    def __init__(self):
        self.registry = registry
        logger.info(
            "Parser initialized with engines: %s",
            ", ".join(self.registry.get_engine_names()),
        )

    def _should_run_pdf_preflight(self, cls: type) -> bool:
        """Enforce PDF structural preflight for real registry engines and builtin parsers,
        while letting routing unit tests inject synthetic stub parsers."""
        if isinstance(self.registry, ParserEngineRegistry):
            return True
        mod = getattr(cls, "__module__", "") or ""
        return mod.startswith("docreader.parser.")

    def _preflight_before_dispatch(
        self,
        file_name: str,
        effective_file_type: str,
        content: bytes,
        engine: str,
        preflight_cfg: PreflightConfig,
    ) -> type:
        if preflight_cfg.enabled and (
            detect_caj_magic(content) is not None
            or effective_file_type in {"caj", "kdh", "nh", "teb"}
        ):
            preflight_file(
                content,
                file_name=file_name,
                file_type=effective_file_type,
                config=preflight_cfg,
                raise_on_error=True,
            )
        cls = self.registry.get_parser_class(engine, effective_file_type)
        if effective_file_type != "pdf" or self._should_run_pdf_preflight(cls):
            preflight_file(
                content,
                file_name=file_name,
                file_type=effective_file_type,
                config=preflight_cfg,
                raise_on_error=True,
            )
        return cls

    def parse_file(
        self,
        file_name: str,
        file_type: str,
        content: bytes,
        parser_engine: Optional[str] = None,
        engine_overrides: Optional[dict[str, Any]] = None,
    ) -> Document:
        """Parse file content to markdown."""
        engine = parser_engine or ""
        overrides = engine_overrides or {}
        logger.info(
            "Parsing file: %s, type: %s, engine: %s",
            file_name,
            file_type,
            engine or "builtin",
        )

        if (file_type or "").strip().lower() == BOOK_PAGES_FILE_TYPE:
            return parse_book_pages(
                content,
                file_name=file_name,
                overrides=overrides,
            )

        effective_file_type = detect_effective_file_type(file_type, content)
        if effective_file_type == PDF_PAGE_FILE_TYPE:
            return inspect_pdf_page(content, overrides.get("page", ""))
        preflight_cfg = PreflightConfig.from_overrides(overrides)
        cls = self._preflight_before_dispatch(
            file_name, effective_file_type, content, engine, preflight_cfg
        )
        logger.info(
            "Creating %s parser instance for %s file",
            cls.__name__,
            effective_file_type,
        )
        parser = cls(
            file_name=file_name,
            file_type=effective_file_type,
            **overrides,
        )

        logger.info("Starting to parse file content, size: %d bytes", len(content))
        result = parser.parse(content)

        if not result.content:
            logger.warning("Parser returned empty content for file: %s", file_name)
        logger.info("Parsed file %s, content length=%d", file_name, len(result.content))
        return result

    def parse_file_stream(
        self,
        file_name: str,
        file_type: str,
        content: bytes,
        parser_engine: Optional[str] = None,
        engine_overrides: Optional[dict[str, Any]] = None,
    ) -> ParsedDocumentStream:
        """Parse a file for ReadStream, using a parser's lazy image path when available."""
        engine = parser_engine or ""
        overrides = engine_overrides or {}
        if (file_type or "").strip().lower() == BOOK_PAGES_FILE_TYPE:
            result = parse_book_pages(
                content,
                file_name=file_name,
                overrides=overrides,
            )
            return ParsedDocumentStream(
                document=result,
                image_count=len(result.images or {}),
            )

        effective_file_type = detect_effective_file_type(file_type, content)
        if effective_file_type == PDF_PAGE_FILE_TYPE:
            result = inspect_pdf_page(content, overrides.get("page", ""))
            return ParsedDocumentStream(document=result, image_count=1)
        preflight_cfg = PreflightConfig.from_overrides(overrides)
        cls = self._preflight_before_dispatch(
            file_name, effective_file_type, content, engine, preflight_cfg
        )
        parser = cls(
            file_name=file_name,
            file_type=effective_file_type,
            **overrides,
        )

        parse_stream = getattr(parser, "parse_stream", None)
        if callable(parse_stream):
            return parse_stream(content)

        # Non-streaming parsers retain their established behavior. Their images
        # are still sent one at a time by ReadStream, but parsing itself may
        # materialize them before the first frame.
        result = parser.parse(content)
        return ParsedDocumentStream(
            document=result,
            image_count=len(result.images or {}),
        )

    def parse_url(
        self,
        url: str,
        title: str,
        parser_engine: Optional[str] = None,
        engine_overrides: Optional[dict[str, Any]] = None,
    ) -> Document:
        """Parse content from a URL to markdown."""
        logger.info("Parsing URL: %s, title: %s", url, title)

        parser = WebParser(title=title)
        logger.info("Starting to parse URL content")
        result = parser.parse(url.encode())

        if not result.content:
            logger.warning("Parser returned empty content for url: %s", url)
        logger.info("Parsed url %s, content length=%d", url, len(result.content))
        return result
