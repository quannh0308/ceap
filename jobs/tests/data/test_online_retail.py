import csv
import io
import zipfile
from datetime import datetime
from pathlib import Path

import pytest
from openpyxl import Workbook

from ceap_jobs.data import __main__ as cli
from ceap_jobs.data.fixtures import RETAIL_HEADER
from ceap_jobs.data.online_retail import (
    ONLINE_RETAIL_URL,
    DownloadError,
    convert_online_retail,
    download_online_retail,
    format_cell,
)


def build_workbook(path: Path) -> Path:
    book = Workbook()
    first = book.active
    assert first is not None
    first.title = "Year 2009-2010"
    first.append(RETAIL_HEADER)
    first.append(
        [489434, "85048", "LED BOX", 12, datetime(2009, 12, 1, 7, 45), 6.95, 13085.0, "UK"]
    )
    second = book.create_sheet("Year 2010-2011")
    second.append(RETAIL_HEADER)
    second.append([536365, "71053", None, 6, datetime(2010, 12, 1, 8, 26), 3.39, None, "UK"])
    second.append(
        [536366, "22633", "HAND WARMER", 6, datetime(2010, 12, 1, 8, 28), 1.85, 17850.0, "UK"]
    )
    book.save(path)
    return path


def zip_bytes(name: str, data: bytes) -> bytes:
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, "w") as archive:
        archive.writestr(name, data)
    return buffer.getvalue()


def test_convert_joins_both_sheets(tmp_path: Path) -> None:
    out = tmp_path / "out.csv"
    assert convert_online_retail(build_workbook(tmp_path / "w.xlsx"), out) == 3
    with out.open(encoding="utf-8", newline="") as handle:
        rows = list(csv.reader(handle))
    assert rows[0] == RETAIL_HEADER
    assert rows[1] == [
        "489434",
        "85048",
        "LED BOX",
        "12",
        "2009-12-01 07:45:00",
        "6.95",
        "13085",
        "UK",
    ]
    assert rows[2][2] == ""
    assert rows[2][6] == ""
    assert len(rows) == 4


def test_download_extracts_the_workbook(tmp_path: Path) -> None:
    seen: list[str] = []

    def fetch(url: str) -> bytes:
        seen.append(url)
        return zip_bytes("online_retail_II.xlsx", b"workbook")

    path = download_online_retail(tmp_path / "raw", fetch)
    assert seen == [ONLINE_RETAIL_URL]
    assert path.read_bytes() == b"workbook"


def test_download_rejects_an_archive_without_a_workbook(tmp_path: Path) -> None:
    with pytest.raises(DownloadError):
        download_online_retail(tmp_path, lambda _: zip_bytes("readme.txt", b"x"))


def test_format_cell() -> None:
    assert format_cell(None) == ""
    assert format_cell(1.5) == "1.5"


def test_cli_downloads_and_converts(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    workbook = build_workbook(tmp_path / "source.xlsx")
    monkeypatch.setattr(cli, "download_online_retail", lambda dest: workbook)
    cli.main(["online-retail", str(tmp_path)])
    assert "online_retail.csv 3 rows" in capsys.readouterr().out
