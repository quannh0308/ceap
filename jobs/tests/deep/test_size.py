import hashlib
from pathlib import Path

import pandas as pd
import pytest

from ceap_jobs.deep import size, xgb

GIB = 1 << 30


def ids(n: int, seed: str = "r") -> list[str]:
    return [hashlib.sha256(f"{seed}{i}".encode()).hexdigest() for i in range(n)]


def export(root: Path, rows: dict[str, int]) -> None:
    for w, n in rows.items():
        (root / w).mkdir(parents=True)
        frame = pd.DataFrame(
            {
                "row_id": ids(n, w),
                "label": [i % 2 for i in range(n)],
                "a": [float(i) for i in range(n)],
                "b": [float(i % 7) for i in range(n)],
                "entity_key": ["k"] * n,
            }
        )
        half = n // 2
        frame.iloc[:half].to_parquet(root / w / "part-0.parquet", index=False)
        frame.iloc[half:].to_parquet(root / w / "part-1.parquet", index=False)


def test_the_rule_matches_the_block_runner() -> None:
    assert size.need(47_305_026, 47_305_026 * 12) == 47_305_026 * (160 + 2 * 32 + 12 * 32) + (
        2 << 30
    )


def test_a_label_with_more_classes_needs_more_memory_per_row() -> None:
    two, fifty = size.need(2_000_000, 12_000_000, 2), size.need(2_000_000, 12_000_000, 50)
    assert fifty - two == 2_000_000 * 48 * size.CLASS_BYTES
    assert size.need(10, 10, 1) == size.need(10, 10, 2)


def test_all_train_rows_are_kept_when_they_fit() -> None:
    assert size.train_share(1_000_000, 200_000, 10, 16 * GIB) == 1.0


def test_train_rows_beyond_the_machine_are_cut_to_a_share_that_fits() -> None:
    total = 16 * GIB
    share = size.train_share(40_000_000, 4_000_000, 12, total)
    per_row = size.ROW_BYTES + 2 * size.CLASS_BYTES + 12 * size.VALUE_BYTES
    held = size.need(4_000_000, 4_000_000 * 12)
    assert 0 < share < 1
    assert held + share * 40_000_000 * per_row <= total * size.USABLE_SHARE + 1


def test_a_calibration_window_beyond_the_machine_is_refused_in_words() -> None:
    words = r"needs about \d+ GB of memory \(.* rows of 12 columns\)"
    with pytest.raises(size.TooBigError, match=words):
        size.train_share(40_000_000, 40_000_000, 12, 16 * GIB)


def test_the_kept_rows_follow_the_row_id_so_a_rerun_keeps_the_same_rows() -> None:
    rows = pd.Series(ids(20_000))
    first, again = size.kept(rows, 0.25), size.kept(rows, 0.25)
    assert first.equals(again)
    assert 0.22 < first.mean() < 0.28
    assert size.kept(rows, 1.0).all()


def test_the_container_limit_wins_over_a_larger_machine(tmp_path: Path) -> None:
    info, limit = tmp_path / "meminfo", tmp_path / "memory.max"
    info.write_text("MemTotal:       16000000 kB\nMemFree: 1 kB\n")
    limit.write_text("8000000000\n")
    assert size.machine_bytes(info, (limit,)) == 8_000_000_000
    limit.write_text("max\n")
    assert size.machine_bytes(info, (limit,)) == 16_000_000 * 1024


def test_the_job_reads_only_the_columns_it_learns_from_and_records_its_share(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    export(tmp_path, {"train": 4000, "calibration": 1000, "test": 1000})
    per_row = size.ROW_BYTES + 2 * size.CLASS_BYTES + 2 * size.VALUE_BYTES
    room = size.need(1000, 2000) + 1000 * per_row
    monkeypatch.setattr(size, "machine_bytes", lambda: int(room / size.USABLE_SHARE) + 1)
    cols = ["row_id", "label", "a", "b"]
    fit, check, test_files, memory = xgb.sized_windows(tmp_path, cols, ["a", "b"])
    assert list(fit.columns) == cols and len(check) == 1000 and len(test_files) == 2
    assert 0.2 < memory["trainShare"] < 0.3
    assert memory["trainRows"] == len(fit) and memory["trainRowsOf"] == 4000
    assert memory["exportRows"] == {"train": 4000, "calibration": 1000, "test": 1000}


def test_a_job_that_cannot_hold_its_data_stops_with_a_plain_reason(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    export(tmp_path / "data", {"train": 100, "calibration": 100, "test": 100})
    failure = tmp_path / "output" / "failure"
    monkeypatch.setattr(size, "FAILURE", failure)
    monkeypatch.setattr(size, "machine_bytes", lambda: 1 * GIB)
    with pytest.raises(SystemExit):
        xgb.sized_windows(tmp_path / "data", ["row_id", "label", "a", "b"], ["a", "b"])
    words = failure.read_text()
    assert "needs about" in words and "this machine has 1 GB" in words
    assert "stopped the job before it read the data" in words


def test_a_run_with_no_label_has_no_class_term() -> None:
    assert (
        size.need(1000, 4000, 0)
        == 1000 * size.ROW_BYTES + 4000 * size.VALUE_BYTES + size.FIXED_BYTES
    )
