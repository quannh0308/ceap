import json

import numpy as np
import pandas as pd
from pyspark.sql import SparkSession

from ceap_jobs.brain import outcome
from ceap_jobs.deep import common, infer
from ceap_jobs.trust.bins import judge_cells


def make_test(n: int = 3000, seed: int = 3) -> pd.DataFrame:
    rng = np.random.default_rng(seed)
    label = rng.integers(0, 2, n)
    score = np.clip(rng.normal(0.4 + 0.2 * label, 0.2), 0, 1)
    rule = np.round(rng.normal(0.5 + 0.05 * label, 0.2), 2)
    return pd.DataFrame({"score": score, "rule": rule, "chance": score, "label": label})


def test_settings_match_glue() -> None:
    assert common.SEARCH == outcome.SEARCH
    assert common.BASE == outcome.BASE
    assert common.CUTS == outcome.CUTS
    assert common.TOO_GOOD_AUC == outcome.TOO_GOOD_AUC


def test_isotonic_and_ap_match_glue() -> None:
    rng = np.random.default_rng(1)
    score, y, w = rng.random(5000), rng.integers(0, 2, 5000).astype(float), np.ones(5000)
    assert common.fit_isotonic(score, y, w) == outcome.fit_isotonic(score, y, w)
    assert common.weighted_ap(score, y, w) == outcome.weighted_ap(score, y, w)


def test_cells_match_spark_cells(spark: SparkSession) -> None:
    test = make_test()
    mine = judge_cells(common.build_cells(test), draws=50)
    theirs = judge_cells(outcome.build_cells(spark.createDataFrame(test)), draws=50)
    for key in ("auc", "rule_auc", "pr_auc", "rule_pr_auc", "calibration"):
        assert abs(mine[key] - theirs[key]) < 1e-3, key
    assert abs(mine["auc_low"] - theirs["auc_low"]) < 0.02


def test_bins_follow_bucketizer() -> None:
    edges = [1.0, 2.0]
    got = common.bin_of(np.array([np.nan, 0.5, 1.0, 1.5, 2.0, 9.0]), edges)
    assert got.tolist() == [0, 0, 1, 1, 2, 2]
    assert common.bin_of(np.array([3.0]), []).tolist() == [0]


def test_split_and_row_id() -> None:
    windows = common.split_windows(np.arange(10.0))
    assert windows.tolist().count("train") == 5 and windows[-1] == "test"
    assert common.make_row_id("a", 1.0) != common.make_row_id("a", 2.0)


def test_judge_flags_too_good() -> None:
    test = make_test()
    test["score"] = test["label"] + np.linspace(0, 0.5, len(test))
    assert common.judge(test, draws=10)["passed"] is False


def test_infer_reads_lines_and_json() -> None:
    lines = b'{"row_id": "a", "text": "x"}\n{"row_id": "b", "text": "y"}\n'
    assert [r["row_id"] for r in infer.input_fn(lines, "application/jsonlines")] == ["a", "b"]
    one = json.dumps({"row_id": "c", "text": "z"})
    assert infer.input_fn(one, "application/json")[0]["row_id"] == "c"
    out = infer.output_fn([{"row_id": "a", "score": 0.5, "chance": 0.4}], "application/jsonlines")
    assert json.loads(out.strip())["chance"] == 0.4
