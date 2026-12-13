import csv
from pathlib import Path

import pytest
from hypothesis import given, settings
from hypothesis import strategies as st

from ceap_jobs.data.__main__ import main
from ceap_jobs.data.synthetic import (
    SyntheticSizeError,
    build_rows,
    count_gaps,
    rows_per_subject,
    write_synthetic,
)


def blank_subjects(rows: list[list[str]]) -> set[str]:
    return {r[1] for r in rows if r[2] == ""}


def test_ten_percent_of_rows_have_a_gap_and_each_gap_can_be_filled(tmp_path: Path) -> None:
    path = tmp_path / "s.csv"
    gaps = write_synthetic(path, 1000, 0.1, 7)
    with path.open(encoding="utf-8", newline="") as handle:
        rows = list(csv.DictReader(handle))
    assert len(rows) == 1000
    assert gaps == 100
    blanks = [r for r in rows if r["Description"] == ""]
    assert len(blanks) == 100
    described = {r["StockCode"]: r["Description"] for r in rows if r["Description"]}
    assert all(r["StockCode"] in described for r in blanks)


def test_the_same_seed_gives_the_same_rows() -> None:
    assert list(build_rows(50, 0.1, 3)) == list(build_rows(50, 0.1, 3))


@settings(max_examples=40, deadline=None)
@given(st.integers(1, 3000), st.floats(0.01, 1))
def test_gap_count_matches_the_blank_subjects(rows: int, share: float) -> None:
    built = list(build_rows(rows, share, 1))
    assert len(blank_subjects(built)) == count_gaps(rows, share)
    assert len(built) == rows


@pytest.mark.parametrize(("rows", "share"), [(0, 0.1), (10, 0), (10, 1.5)])
def test_bad_sizes_are_refused(rows: int, share: float) -> None:
    with pytest.raises(SyntheticSizeError):
        list(build_rows(rows, share, 1))


def test_rows_per_subject() -> None:
    assert rows_per_subject(0.1) == 10
    assert rows_per_subject(1) == 1


def test_the_cli_writes_the_file(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    main(["synthetic", str(tmp_path / "s.csv"), "--rows", "20"])
    assert "20 rows 2 gaps" in capsys.readouterr().out
