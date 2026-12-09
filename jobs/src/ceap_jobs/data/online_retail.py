import csv
import io
import urllib.request
import zipfile
from collections.abc import Callable
from datetime import datetime
from pathlib import Path

from openpyxl import load_workbook

ONLINE_RETAIL_URL = "https://archive.ics.uci.edu/static/public/502/online+retail+ii.zip"
WORKBOOK_NAME = "online_retail_II.xlsx"
CSV_NAME = "online_retail.csv"


class DownloadError(Exception):
    pass


def fetch_url(url: str) -> bytes:
    with urllib.request.urlopen(url, timeout=300) as response:
        data: bytes = response.read()
        return data


def download_online_retail(dest: Path, fetch: Callable[[str], bytes] = fetch_url) -> Path:
    dest.mkdir(parents=True, exist_ok=True)
    archive = zipfile.ZipFile(io.BytesIO(fetch(ONLINE_RETAIL_URL)))
    members = [name for name in archive.namelist() if name.lower().endswith(".xlsx")]
    if not members:
        raise DownloadError(f"{ONLINE_RETAIL_URL} holds no .xlsx workbook")
    target = dest / WORKBOOK_NAME
    target.write_bytes(archive.read(members[0]))
    return target


def format_cell(value: object) -> str:
    if value is None:
        return ""
    if isinstance(value, datetime):
        return value.strftime("%Y-%m-%d %H:%M:%S")
    return str(value)


def convert_online_retail(xlsx: Path, out_csv: Path) -> int:
    workbook = load_workbook(xlsx, read_only=True)
    count = 0
    with out_csv.open("w", encoding="utf-8", newline="") as handle:
        writer = csv.writer(handle, lineterminator="\n")
        for index, sheet in enumerate(workbook.worksheets):
            rows = sheet.iter_rows(values_only=True)
            header = next(rows, None)
            if header is None:
                continue
            if index == 0:
                writer.writerow([format_cell(cell) for cell in header])
            for row in rows:
                writer.writerow([format_cell(cell) for cell in row])
                count += 1
    workbook.close()
    return count
