import csv
import random
from collections.abc import Iterator
from datetime import timedelta
from pathlib import Path

from ceap_jobs.data.fixtures import COLORS, COUNTRIES, ITEMS, RETAIL_HEADER, RETAIL_START, THINGS

DEFAULT_ROWS = 10_000_000
DEFAULT_GAP_SHARE = 0.1
SALE_DAYS = 300


class SyntheticSizeError(ValueError):
    pass


def rows_per_subject(gap_share: float) -> int:
    if not 0 < gap_share <= 1:
        raise SyntheticSizeError(f"gap share {gap_share} must be above 0 and at most 1")
    return max(1, round(1 / gap_share))


def describe(code: int) -> str:
    color = COLORS[code % len(COLORS)]
    thing = THINGS[code // 10 % len(THINGS)]
    return f"{color} {thing} {ITEMS[code // 100 % len(ITEMS)]}"


def build_rows(rows: int, gap_share: float, seed: int) -> Iterator[list[str]]:
    if rows < 1:
        raise SyntheticSizeError(f"rows {rows} must be at least 1")
    per = rows_per_subject(gap_share)
    rng = random.Random(seed)
    for i in range(rows):
        code = i // per
        when = RETAIL_START + timedelta(days=i % SALE_DAYS, minutes=i % 600)
        yield [
            f"S{i // 4:08d}",
            f"Z{code:08d}",
            "" if i % per == 0 else describe(code),
            str(rng.randint(1, 24)),
            when.strftime("%Y-%m-%d %H:%M:%S"),
            f"{1 + code % 997 / 100:.2f}",
            str(12000 + rng.randint(0, 9999)),
            COUNTRIES[i % len(COUNTRIES)],
        ]


def count_gaps(rows: int, gap_share: float) -> int:
    per = rows_per_subject(gap_share)
    return (rows + per - 1) // per


def write_synthetic(path: Path, rows: int, gap_share: float, seed: int) -> int:
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("w", encoding="utf-8", newline="") as handle:
        writer = csv.writer(handle, lineterminator="\n")
        writer.writerow(RETAIL_HEADER)
        writer.writerows(build_rows(rows, gap_share, seed))
    return count_gaps(rows, gap_share)
