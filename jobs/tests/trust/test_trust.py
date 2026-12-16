import math
import random
from datetime import datetime, timedelta

import pytest
from hypothesis import given
from hypothesis import strategies as hs
from pyspark.sql import SparkSession

from ceap_jobs.brain.judge import count_top, measure_calibration
from ceap_jobs.trust.calibrate import (
    apply_calibration,
    build_reliability,
    fit_calibration,
    fit_isotonic,
    fit_platt,
    measure_brier,
    to_logit,
)
from ceap_jobs.trust.checks import FAILED, PASSED, Maturity, Split, check_labels
from ceap_jobs.trust.intervals import bootstrap_intervals
from ceap_jobs.trust.recipe import (
    describe_rows,
    list_code_versions,
    read_snapshot,
    read_version,
    weigh_classes,
)
from ceap_jobs.trust.stats import count_top_fast

START = datetime(2020, 1, 1)


def make_split(labels: list[int], prefix: str) -> Split:
    return Split(labels, [f"{prefix}{i}" for i in range(len(labels))])


def balanced(n: int, rate: float, seed: int = 1) -> list[int]:
    rng = random.Random(seed)
    return [int(rng.random() < rate) for _ in range(n)]


def test_checks_pass_on_a_rare_outcome() -> None:
    train, test = balanced(4000, 0.05), balanced(1000, 0.05, 2)
    noise = [random.Random(i).random() for i in range(4000)]
    report = check_labels(make_split(train, "a"), make_split(test, "b"), {"noise": noise})
    assert report.passed and report.state == PASSED, report.reason
    assert 0.03 < report.base_rate < 0.07
    assert report.reason == "passed all label checks"
    assert {c["name"] for c in report.checks} == {
        "positives",
        "negatives",
        "top10",
        "maturity",
        "entities",
        "leak",
    }


def test_a_replay_with_mostly_positives_fails_the_negatives_check() -> None:
    labels = [0] * 13 + [1] * 987
    random.Random(4).shuffle(labels)
    report = check_labels(make_split(labels[:800], "a"), make_split(labels[800:], "b"), {})
    assert report.state == FAILED
    failed = [c["name"] for c in report.checks if not c["passed"]]
    assert failed == ["negatives"]
    assert report.reason.startswith("failed checks: negatives")
    assert report.as_dict()["baseRate"] == 0.987


def test_checks_catch_leaks_shared_entities_short_top_and_unripe_labels() -> None:
    train = balanced(500, 0.3)
    test = [1] * 3 + [0] * 97
    leak = [float(y) for y in train]
    ends = [START + timedelta(days=i) for i in range(600)]
    maturity = Maturity(ends, START + timedelta(days=500), 180)
    report = check_labels(
        make_split(train, "a"),
        Split(test, ["a0", *[f"b{i}" for i in range(99)]]),
        {"x": leak},
        maturity,
    )
    failed = {c["name"] for c in report.checks if not c["passed"]}
    assert failed == {"positives", "top10", "leak", "entities", "maturity"}
    assert "x has AUC 1.000" in report.reason


def test_leak_check_reads_a_reversed_feature_and_skips_missing_values() -> None:
    train = balanced(300, 0.5)
    values = [float("nan") if i % 5 == 0 else -float(y) for i, y in enumerate(train)]
    report = check_labels(
        make_split(train, "a"), make_split(balanced(100, 0.5, 3), "b"), {"x": values}
    )
    assert [c["name"] for c in report.checks if not c["passed"]] == ["leak"]


def test_isotonic_is_monotone_and_fits_the_observed_rates() -> None:
    rng = random.Random(3)
    raw = [rng.random() for _ in range(3000)]
    labels = [int(rng.random() < p**2) for p in raw]
    cal = fit_isotonic(raw, labels)
    out = apply_calibration(cal, sorted(raw))
    assert all(a <= b + 1e-12 for a, b in zip(out, out[1:], strict=False))
    fixed = apply_calibration(cal, raw)
    assert measure_calibration(fixed, labels) < measure_calibration(raw, labels)
    assert measure_brier(fixed, labels) < measure_brier(raw, labels)


def test_platt_fits_a_shifted_score() -> None:
    rng = random.Random(5)
    raw = [rng.random() * 0.98 + 0.01 for _ in range(4000)]
    labels = [int(rng.random() < 1 / (1 + math.exp(1 - 2 * to_logit(p)))) for p in raw]
    cal = fit_platt(raw, labels)
    assert cal["method"] == "platt"
    fixed = apply_calibration(cal, raw)
    assert measure_calibration(fixed, labels) < 0.05 < measure_calibration(raw, labels)


def test_calibration_method_follows_the_test_size() -> None:
    raw, labels = [0.1, 0.9, 0.2, 0.8], [0, 1, 0, 1]
    assert fit_calibration(raw, labels, 999)["method"] == "platt"
    assert fit_calibration(raw, labels, 1000)["method"] == "isotonic"


def test_reliability_table_matches_the_calibration_error() -> None:
    labels = [1, 0, 0, 0, 0, 0, 0, 0, 0, 0]
    table = build_reliability([0.1] * 10, labels)
    assert len(table) == 10 and sum(b["examples"] for b in table) == 10
    gaps = sum(abs(b["predicted"] - b["observed"]) for b in table) / len(table)
    assert gaps == pytest.approx(measure_calibration([0.1] * 10, labels))
    assert measure_brier([], []) == 0.0


@given(hs.lists(hs.tuples(hs.floats(0, 1), hs.integers(0, 1)), min_size=1, max_size=50))
def test_fast_top_count_matches_the_plain_count(pairs: list[tuple[float, int]]) -> None:
    import numpy as np

    scores, labels = [p[0] for p in pairs], [p[1] for p in pairs]
    assert count_top_fast(np.asarray(scores), np.asarray(labels)) == count_top(scores, labels)


def test_intervals_hold_the_point_values() -> None:
    rng = random.Random(9)
    labels = [int(rng.random() < 0.2) for _ in range(800)]
    model = [y + rng.random() for y in labels]
    rule = [rng.random() for _ in labels]
    found = bootstrap_intervals(model, rule, labels, draws=200)
    assert set(found) == {"auc", "aucGap", "gainAtTop"}
    assert found["auc"]["low"] <= found["auc"]["high"] <= 1
    assert found["aucGap"]["low"] > 0 and found["gainAtTop"]["low"] > 0
    assert bootstrap_intervals(model, rule, labels, draws=200) == found


def test_recipe_parts(spark: SparkSession) -> None:
    times = [START + timedelta(days=i) for i in (3, 1, 2)]
    assert describe_rows(times) == {
        "rows": 3,
        "from": "2020-01-02T00:00:00Z",
        "to": "2020-01-04T00:00:00Z",
    }
    assert describe_rows([]) == {"rows": 0}
    assert weigh_classes([1, 0, 0, 0]) == 3.0 and weigh_classes([0, 0]) == 1.0
    code = list_code_versions("abc1234", "sagemaker-xgboost:1.7-1")
    assert code["gitSha"] == "abc1234" and code["xgboost"] == "sagemaker-xgboost:1.7-1"
    assert list_code_versions("")["gitSha"] == "unknown"
    assert read_version("no-such-package-here") == "not installed"
    spark.sql("DROP TABLE IF EXISTS local.ceap.snap_probe")
    spark.createDataFrame([(1,)], "a int").writeTo("local.ceap.snap_probe").using(
        "iceberg"
    ).create()
    assert (read_snapshot(spark, "local.ceap.snap_probe") or "").isdigit()
    assert read_snapshot(spark, "local.ceap.no_such_table") is None


def test_reliability_has_ten_bins_whatever_the_row_count() -> None:
    chances = [i / 1005 for i in range(1005)]
    table = build_reliability(chances, [i % 2 for i in range(1005)])
    assert len(table) == 10 and sum(b["examples"] for b in table) == 1005
    assert len(build_reliability([0.2, 0.4], [0, 1])) == 2
