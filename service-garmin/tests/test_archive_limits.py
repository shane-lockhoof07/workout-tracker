"""An export cannot expand beyond what the service can hold."""

from __future__ import annotations

import io
import sys
import zipfile
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import importer


def zip_of(files: dict[str, bytes]) -> bytes:
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as z:
        for name, data in files.items():
            z.writestr(name, data)
    return buf.getvalue()


CSV = b"Activity Type,Date,Title,Distance,Time\nRunning,2026-11-01 07:00:00,Run,5.0,00:30:00\n"


def test_a_normal_archive_parses():
    out = importer.parse_archive(zip_of({"a/acts.csv": CSV}))
    assert out["csv_rows"] >= 0 and out["skipped_too_large"] == 0


def test_an_oversized_member_is_skipped_not_read(monkeypatch):
    monkeypatch.setattr(importer, "MAX_MEMBER_BYTES", 1000)
    # Compresses to almost nothing: the classic bomb shape.
    out = importer.parse_archive(zip_of({"huge.csv": b"0" * 50_000, "ok.csv": CSV}))
    assert out["skipped_too_large"] == 1


def test_a_lying_header_is_still_capped(monkeypatch):
    # The declared size is checked first, but the read itself is bounded too.
    monkeypatch.setattr(importer, "MAX_MEMBER_BYTES", 1000)
    data = zip_of({"huge.csv": b"0" * 50_000})
    z = zipfile.ZipFile(io.BytesIO(data))
    info = z.infolist()[0]
    info.file_size = 10  # pretend
    # Either the cap trips, or zipfile stops at the declared size and fails
    # the CRC: both mean nothing beyond the limit is ever decompressed.
    with pytest.raises((importer.ArchiveTooLarge, zipfile.BadZipFile)):
        importer._read_capped(z, info, 1000)


def test_the_total_is_capped(monkeypatch):
    monkeypatch.setattr(importer, "MAX_TOTAL_BYTES", 150)
    with pytest.raises(importer.ArchiveTooLarge):
        importer.parse_archive(zip_of({"a.csv": CSV, "b.csv": CSV}))


def test_other_files_are_never_decompressed(monkeypatch):
    monkeypatch.setattr(importer, "MAX_TOTAL_BYTES", 10)
    out = importer.parse_archive(zip_of({"photo.jpg": b"x" * 5000}))
    assert out["activities"] == []
