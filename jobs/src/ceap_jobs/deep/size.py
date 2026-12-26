"""The memory rule of a CPU training job, checked on the export it actually reads.

The block runner picks the machine with the same numbers (services/cmd/blockrun/smsize.go)
from the rows and columns it measured. Here the job measures the export's own rows from the
parquet footers and the machine's own memory, keeps the calibration window whole and streams
the test window, and when the train window still does not fit, it learns from a share of the
train rows that does fit, picked by row id, and records that share. When not even the
calibration window fits, the job stops before it reads any rows with a reason in plain words,
which SageMaker shows as the job's failure reason.
"""

from __future__ import annotations

from pathlib import Path
from typing import Any

import pandas as pd

VALUE_BYTES = 32
ROW_BYTES = 160
CLASS_BYTES = 32
BINARY = 2
FIXED_BYTES = 2 << 30
USABLE_SHARE = 0.8
GIB = 1 << 30
FAILURE = Path("/opt/ml/output/failure")
LIMITS = (
    Path("/sys/fs/cgroup/memory.max"),
    Path("/sys/fs/cgroup/memory/memory.limit_in_bytes"),
)


class TooBigError(Exception):
    """The export does not fit the machine even with no train row."""


def class_term(classes: int) -> int:
    """The bytes a row's label costs: none for a run with no label (classes 0), else a gradient,
    a prediction and a score per class, at least two."""
    return 0 if classes == 0 else max(classes, BINARY) * CLASS_BYTES


def need(rows: int, values: int, classes: int = BINARY) -> int:
    return rows * (ROW_BYTES + class_term(classes)) + values * VALUE_BYTES + FIXED_BYTES


def gb(n: float) -> float:
    return round(n / GIB, 2)


def machine_bytes(meminfo: Path = Path("/proc/meminfo"), limits: tuple[Path, ...] = LIMITS) -> int:
    """The machine's memory, or the container's limit when that is lower."""
    total = 0
    for line in meminfo.read_text().splitlines():
        if line.startswith("MemTotal:"):
            total = int(line.split()[1]) * 1024
    for p in limits:
        try:
            raw = p.read_text().strip()
        except OSError:
            continue
        if raw.isdigit() and 0 < int(raw) < total:
            total = int(raw)
    return total


def files_of(root: Path, name: str) -> list[Path]:
    return sorted(f for f in (root / name).rglob("*") if f.is_file() and not f.name.startswith("_"))


def rows_of(files: list[Path]) -> int:
    import pyarrow.parquet as pq

    return sum(pq.ParquetFile(f).metadata.num_rows for f in files)


def train_share(
    train_rows: int, held_rows: int, columns: int, total: int, classes: int = BINARY
) -> float:
    """The share of train rows that fit beside the whole calibration window: 1.0 when all fit."""
    room = int(total * USABLE_SHARE) - need(held_rows, held_rows * columns, classes)
    per_row = ROW_BYTES + class_term(classes) + columns * VALUE_BYTES
    if room >= train_rows * per_row:
        return 1.0
    if room < per_row * min(train_rows, 1000):
        rows = train_rows + held_rows
        needed = gb(need(rows, rows * columns, classes))
        raise TooBigError(
            f"the training data needs about {needed:.0f} GB of memory"
            f" ({rows:,} rows of {columns} columns), and this machine has {gb(total):.0f} GB,"
            f" of which a job counts on {gb(total * USABLE_SHARE):.0f} GB"
        )
    return room / (train_rows * per_row)


def kept(row_ids: pd.Series[Any], share: float) -> Any:
    """The rows a share keeps, by the first 8 hex digits of the row id, so a rerun keeps the
    same rows."""
    cut = int(share * 0xFFFFFFFF)
    return row_ids.astype(str).str[:8].map(lambda h: int(h, 16) <= cut)


def read(files: list[Path], columns: list[str], share: float = 1.0) -> pd.DataFrame:
    parts = []
    for f in files:
        part = pd.read_parquet(f, columns=columns)
        if share < 1.0:
            part = part[kept(part["row_id"], share).to_numpy(dtype=bool)]
        parts.append(part)
    if not parts:
        return pd.DataFrame(columns=columns)
    return pd.concat(parts, ignore_index=True)


def peak_bytes(status: Path = Path("/proc/self/status")) -> int:
    try:
        for line in status.read_text().splitlines():
            if line.startswith("VmHWM:"):
                return int(line.split()[1]) * 1024
    except OSError:
        pass
    return -1


def fail(words: str, path: Path | None = None) -> None:
    """Writes the reason SageMaker shows for the job, then stops the job."""
    target = path or FAILURE
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_text(words[:1000])
    raise SystemExit(1)
