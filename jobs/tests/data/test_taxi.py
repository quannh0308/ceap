from collections import Counter
from pathlib import Path

from ceap_jobs.data.taxi import (
    TAXI_DAYS,
    TAXI_SHORT_ROWS,
    generate_taxi_trips,
    write_taxi_trips,
)


def count_by_day(rows: list[list[str]]) -> Counter[str]:
    return Counter(row[1][:10] for row in rows)


def test_missing_day_has_no_rows_and_short_day_is_small() -> None:
    counts = count_by_day(generate_taxi_trips(42, TAXI_DAYS, [9], [4]))
    assert "2026-01-10" not in counts
    assert counts["2026-01-05"] == TAXI_SHORT_ROWS
    assert len(counts) == TAXI_DAYS - 1
    assert min(v for k, v in counts.items() if k != "2026-01-05") >= 36


def test_same_seed_gives_same_rows() -> None:
    assert generate_taxi_trips(1, 3, [], []) == generate_taxi_trips(1, 3, [], [])
    assert generate_taxi_trips(1, 3, [], []) != generate_taxi_trips(2, 3, [], [])


def test_committed_fixture_matches_generator(tmp_path: Path) -> None:
    committed = Path(__file__).parents[3] / "fixtures" / "taxi_trips.csv"
    assert write_taxi_trips(tmp_path, 42).read_bytes() == committed.read_bytes()
