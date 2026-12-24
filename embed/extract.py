"""File-type dispatch for text extraction; returns 1-indexed (page, text) pairs."""
from __future__ import annotations

import os
from contextlib import contextmanager
from typing import BinaryIO, Iterator


class ExtractionError(Exception):
    """Raised when a file's content cannot be extracted into text."""


# A page's extracted text paired with its 1-indexed source page number.
Page = tuple[int, str]


_PLAINTEXT_MIMES = {
    "text/plain", "text/markdown", "text/csv", "text/yaml",
    "application/json", "application/x-yaml",
}

_PLAINTEXT_EXTS = {
    ".txt", ".md", ".csv", ".log", ".json", ".yaml", ".yml",
    ".go", ".py", ".js", ".ts", ".tsx", ".vue", ".rs", ".java",
    ".c", ".cpp", ".h", ".hpp", ".sh", ".rb", ".kt", ".swift",
}

_IMAGE_EXTS = {".jpg", ".jpeg", ".png", ".heic", ".tif", ".tiff", ".bmp"}


def extract_text(path: str, mime_hint: str | None = None) -> list[Page]:
    """Extract text from a file as a list of (page, text) pairs; raises ExtractionError for unsupported types."""
    ext = os.path.splitext(path)[1].lower()
    mime = (mime_hint or "").lower()

    if mime in _PLAINTEXT_MIMES or ext in _PLAINTEXT_EXTS:
        return [(1, _read_plaintext(path))]
    if ext == ".pdf" or mime == "application/pdf":
        return _extract_pdf(path)
    if ext == ".docx":
        return [(1, _extract_docx(path))]
    if ext == ".xlsx":
        return _extract_xlsx(path)
    if ext == ".pptx":
        return _extract_pptx(path)
    if mime.startswith("image/") or ext in _IMAGE_EXTS:
        return [(1, _ocr_image(path))]

    raise ExtractionError(f"unsupported file type: ext={ext} mime={mime}")


def _read_plaintext(path: str) -> str:
    with open(path, "r", encoding="utf-8", errors="replace") as fh:
        return fh.read()


@contextmanager
def _open_document(path: str) -> Iterator[BinaryIO]:
    """Open a document for parsing; errors in the body become ExtractionError, errors opening the file do not."""
    with open(path, "rb") as fh:
        try:
            yield fh
        except Exception as e:
            raise ExtractionError(f"could not read document: {e}") from e


def _extract_pdf(path: str) -> list[Page]:
    import pypdf

    pages: list[Page] = []
    with _open_document(path) as fh:
        reader = pypdf.PdfReader(fh)
        if reader.is_encrypted:
            raise ExtractionError("pdf is encrypted")

        for page_index, page in enumerate(reader.pages, start=1):
            text = (page.extract_text() or "").strip()
            if not text:
                try:
                    pil_img = page.to_image() if hasattr(page, "to_image") else None
                except Exception:
                    pil_img = None
                if pil_img is not None:
                    text = _ocr(pil_img)
            if text:
                pages.append((page_index, text))
    return pages


def _extract_docx(path: str) -> str:
    from docx import Document as DocxDocument
    with _open_document(path) as fh:
        return "\n".join(p.text for p in DocxDocument(fh).paragraphs if p.text)


def _extract_xlsx(path: str) -> list[Page]:
    from openpyxl import load_workbook
    pages: list[Page] = []
    with _open_document(path) as fh:
        wb = load_workbook(filename=fh, read_only=True, data_only=True)
        for sheet_index, sheet in enumerate(wb.worksheets, start=1):
            rows = (
                " ".join(str(c) for c in row if c is not None)
                for row in sheet.iter_rows(values_only=True)
            )
            text = "\n".join(r for r in rows if r)
            if text:
                pages.append((sheet_index, text))
    return pages


def _extract_pptx(path: str) -> list[Page]:
    from pptx import Presentation
    pages: list[Page] = []
    with _open_document(path) as fh:
        for slide_index, slide in enumerate(Presentation(fh).slides, start=1):
            parts = [shape.text for shape in slide.shapes
                     if hasattr(shape, "text") and shape.text]
            text = "\n".join(parts)
            if text:
                pages.append((slide_index, text))
    return pages


# Tesseract per-word confidence (0-100) below which a word is discarded.
_MIN_WORD_CONF = 60


def _looks_legible(text: str) -> bool:
    """Reject OCR output that is mostly punctuation or stray single letters."""
    tokens = text.split()
    if not tokens:
        return False
    nonspace = [c for c in text if not c.isspace()]
    alpha_ratio = sum(c.isalnum() for c in nonspace) / len(nonspace)
    avg_token_len = sum(len(t) for t in tokens) / len(tokens)
    return alpha_ratio >= 0.7 and avg_token_len >= 2.5


def _ocr(img) -> str:
    import pytesseract
    data = pytesseract.image_to_data(img, output_type=pytesseract.Output.DICT)
    words = [w for w, c in zip(data["text"], data["conf"])
             if w.strip() and float(c) >= _MIN_WORD_CONF]
    text = " ".join(words)
    return text if _looks_legible(text) else ""


def _ocr_image(path: str) -> str:
    from PIL import Image
    try:
        import pytesseract  # ensure a clear error before opening the image
    except ImportError as e:
        raise ExtractionError(f"OCR unavailable: {e}") from e
    with _open_document(path) as fh:
        img = Image.open(fh)
        img.load()
    return _ocr(img)
