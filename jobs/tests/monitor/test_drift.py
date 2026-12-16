from typing import Any

import numpy as np
import pytest

from ceap_jobs.monitor import drift, stats
from ceap_jobs.monitor.kinds import CATEGORICAL, CONTINUOUS, COUNT


def test_bins_drop_duplicate_edges() -> None:
    spec = stats.build_spec(CONTINUOUS, [0, 0, 0, 0, 0, 0, 1, 2, 3, 4])
    assert spec["edges"] == sorted(set(spec["edges"]))
    assert spec["edges"] == [0.0, 0.4, 1.3, 2.2, 3.1]
    assert stats.count_bins(spec) == len(spec["edges"]) + 1


def test_count_bins_are_zero_to_five_and_six_or_more() -> None:
    spec = stats.build_spec(COUNT, [0, 1, 9])
    idx = stats.assign_bins(spec, [0, 1, 5, 6, 40, None])
    assert idx.tolist() == [0, 1, 5, 6, 6, stats.MISSING]
    assert stats.label_bins(spec)[-1] == "6 or more"


def test_categorical_keeps_the_top_twenty_and_other() -> None:
    values = [f"s{i}" for i in range(25) for _ in range(30 - i)]
    spec = stats.build_spec(CATEGORICAL, values)
    assert len(spec["values"]) == 20
    assert stats.label_bins(spec)[-1] == "other"


def test_a_new_category_does_not_move_other_values() -> None:
    spec = stats.build_spec(CATEGORICAL, ["SP", "RJ", "MG"])
    before = stats.assign_bins(spec, ["SP", "RJ", "MG"]).tolist()
    after = stats.assign_bins(spec, ["SP", "RJ", "MG", "XX"]).tolist()
    assert after[:3] == before
    assert after[3] == len(spec["values"])


def test_psi_of_equal_shares_is_zero() -> None:
    assert stats.measure_psi([0.5, 0.5], [0.5, 0.5]) == 0


def test_psi_of_a_known_shift() -> None:
    got = stats.measure_psi([0.5, 0.5], [0.8, 0.2])
    want = (0.8 - 0.5) * np.log(0.8 / 0.5) + (0.2 - 0.5) * np.log(0.2 / 0.5)
    assert got == pytest.approx(want)


def test_an_empty_bin_uses_the_floor() -> None:
    got = stats.measure_psi([0.5, 0.5, 0.0], [0.5, 0.5, 0.0])
    assert got == 0
    assert np.isfinite(stats.measure_psi([1.0, 0.0], [0.0, 1.0]))


def test_ks_of_a_known_shift() -> None:
    a = np.arange(100, dtype=np.float64)
    assert stats.measure_ks(a, a) == 0
    assert stats.measure_ks(a, a + 50) == pytest.approx(0.5)


def normal_rows(n: int, seed: int, shift: float = 0.0) -> list[dict[str, Any]]:
    rng = np.random.default_rng(seed)
    days = rng.normal(10 + shift, 3, n)
    items = rng.poisson(1.2, n)
    states = rng.choice(["SP", "RJ", "MG", "BA"], n, p=[0.4, 0.3, 0.2, 0.1])
    return [
        {"days": float(d), "items": float(i), "state": str(s)}
        for d, i, s in zip(days, items, states, strict=True)
    ]


KINDS = {"days": CONTINUOUS, "items": COUNT, "state": CATEGORICAL}


def reference(n: int = 6000) -> tuple[dict[str, Any], list[dict[str, Any]]]:
    rows = normal_rows(n, 1)
    return drift.build_reference(rows, rows[:1000], [r["days"] / 20 for r in rows], KINDS)


def compare(now: list[dict[str, Any]], draws: int = 100) -> dict[str, Any]:
    ref, sample = reference()
    return drift.compare(ref, sample, now, [(r["days"] or 10) / 20 for r in now], draws)


def test_ks_is_skipped_on_count_and_categorical_features() -> None:
    got = {r["feature"]: r for r in compare(normal_rows(2000, 2))["features"]}
    assert "ks" in got["days"]
    assert "ks" not in got["items"]
    assert "ks" not in got["state"]


def test_too_few_records_marks_nothing() -> None:
    got = compare(normal_rows(52, 2))
    assert got == {"records": 52, "tooFew": True, "features": [], "prediction": None}


def test_no_shift_on_five_thousand_flags_nothing() -> None:
    got = compare(normal_rows(5000, 3), draws=200)
    assert {r["state"] for r in got["features"]} == {drift.STABLE}
    assert got["prediction"]["state"] == drift.STABLE


def test_a_known_shift_is_drifted() -> None:
    got = {r["feature"]: r for r in compare(normal_rows(3000, 4, shift=3.0))["features"]}
    assert got["days"]["state"] == drift.DRIFTED
    assert got["days"]["ks"] > got["days"]["nullKs"]


def test_a_point_mass_count_feature_is_not_flagged() -> None:
    rows = [{"n": 0.0} for _ in range(4000)]
    ref, sample = drift.build_reference(rows, rows, [0.1] * 4000, {"n": COUNT})
    got = drift.compare(ref, sample, rows[:3000], [0.1] * 3000, 100)
    assert got["features"][0]["state"] == drift.STABLE


def test_a_missing_share_move_of_eleven_points_is_drifted() -> None:
    now = normal_rows(3000, 5)
    for r in now[:330]:
        r["days"] = None
    got = {r["feature"]: r for r in compare(now)["features"]}
    assert got["days"]["missingNow"] == pytest.approx(0.11)
    assert got["days"]["state"] == drift.DRIFTED


def test_skew_compares_the_train_split_with_the_reference_scoring_records() -> None:
    scoring = [{"days": None} for _ in range(900)] + [{"days": 5.0} for _ in range(100)]
    train = [{"days": float(i % 20)} for i in range(1000)]
    ref, sample = drift.build_reference(scoring, train, [0.2] * 1000, {"days": CONTINUOUS})
    assert ref["skew"]["days"]["skewed"]
    assert ref["skew"]["days"]["missingScoring"] == pytest.approx(0.9)
    assert ref["records"] == 1000
    assert len(sample) == 1000
