from typing import Any

import numpy as np
import pandas as pd
import pytest
from pyspark import RDD
from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.blocks import card, contract, judge_big, judge_step
from ceap_jobs.brain import outcome
from ceap_jobs.brain.outcome import fit_isotonic
from ceap_jobs.deep import split
from ceap_jobs.train.job import measure_ece, score_auc
from ceap_jobs.trust import bins
from ceap_jobs.trust.curves import curves_of_scores
from ceap_jobs.trust.stats import score_auc_fast
from tests.blocks.test_judge_step import (
    Store,
    binary_scores,
    binary_table,
    cand,
    inputs_of,
    multi_scores,
    multi_table,
    objects,
)

DRAWS = 60


def both(store: Store, spark: SparkSession, found: list[dict[str, Any]], **manifest: Any) -> Any:
    small = inputs_of(store, spark, **manifest)
    big = inputs_of(store, spark, **manifest)
    big.cell_cap = 0
    a = judge_step.judge_all(small, [dict(c) for c in found], DRAWS)
    b = judge_step.judge_all(big, [dict(c) for c in found], DRAWS)
    assert not small.big and big.big
    return a, b, small, big


def by_id(out: dict[str, Any]) -> dict[str, dict[str, Any]]:
    return {c["id"]: c for c in out["candidates"]}


def test_the_big_path_gives_the_same_binary_verdicts_and_numbers(spark: SparkSession) -> None:
    df, store = binary_table(), Store()
    store.add_export(df)
    y = df["label"].to_numpy()
    base = binary_scores(y, 1.5, 1)
    near = base + np.random.default_rng(9).normal(0, 0.02, (len(y), 1))
    found = [
        cand("finetune-sagemaker", "finetune", store.add_scores("ft", df, near)),
        cand("embed_xgboost-sagemaker", "embed_xgboost", store.add_scores("ex", df, base)),
    ]
    a, b, small, big = both(store, spark, found)
    assert a["winner"] == b["winner"] == "embed_xgboost-sagemaker"
    assert a["ruleWords"] == b["ruleWords"]
    for name, x in by_id(a).items():
        y2 = by_id(b)[name]
        assert x["status"] == y2["status"] and x["reason"] == y2["reason"]
        for key in ("auc", "rule_auc", "pr_auc", "calibration", "auc_low", "auc_high"):
            assert abs(x["measured"][key] - y2["measured"][key]) < 0.01, key
    assert small.manifest["splitCheck"] == big.manifest["splitCheck"]
    contract.validate_file("card", card.build(big.manifest, {}, b))


def test_the_big_path_gives_the_same_rank_numbers(spark: SparkSession) -> None:
    df, store = binary_table(), Store()
    store.add_export(df)
    key = store.add_scores("ex", df, binary_scores(df["label"].to_numpy(), 1.5, 1))
    a, b, _, _ = both(store, spark, [cand("e", "embed_xgboost", key)], purpose="rank", k=50)
    ra, rb = a["candidates"][0]["measured"]["rank"], b["candidates"][0]["measured"]["rank"]
    for name in ("k", "valueAtBudget", "championValue", "gainAtBudget"):
        assert ra[name] == rb[name], name
    assert abs(ra["auc"] - rb["auc"]) < 1e-12 and abs(ra["calibration"] - rb["calibration"]) < 1e-3
    assert a["candidates"][0]["status"] == b["candidates"][0]["status"]
    assert a["candidates"][0]["reason"] == b["candidates"][0]["reason"]


def test_the_big_path_gives_the_same_multi_class_verdict(spark: SparkSession) -> None:
    df, classes = multi_table({"a": 1300, "b": 1300, "c": 1300, "d": 520, "e": 520})
    store = Store()
    store.add_export(df)
    strong = store.add_scores("ft", df, multi_scores(df, classes, 2.5))
    weak = store.add_scores("ex", df, multi_scores(df, classes, 2.3))
    found = [cand("finetune-sagemaker", "finetune", strong), cand("ex", "embed_xgboost", weak)]
    a, b, _, big = both(store, spark, found, classes=classes)
    assert a["winner"] == b["winner"]
    for name, x in by_id(a).items():
        ma, mb = x["measured"], by_id(b)[name]["measured"]
        assert x["status"] == by_id(b)[name]["status"]
        assert ma["confusion"] == mb["confusion"] and ma["classes"] == mb["classes"]
        assert abs(ma["macro_auc"] - mb["macro_auc"]) < 0.002
        assert abs(ma["log_loss"] - mb["log_loss"]) < 0.01
        for key in ("auc_low", "skill_low", "calibration"):
            assert abs(ma[key] - mb[key]) < 0.03, key
        assert ma["curves"].keys() == mb["curves"].keys()
    contract.validate_file("card", card.build(big.manifest, {}, b))


def test_the_big_path_gives_the_same_forecast_verdict(spark: SparkSession) -> None:
    df = binary_table()
    fc = df.assign(label=df["bytes"], baseline=df["bytes"] * 1.3)
    store = Store()
    store.add_export(fc)
    key = store.add_scores("f", fc, pd.DataFrame({"raw": fc["bytes"].to_numpy() * 1.02}))
    found = [cand("embed_xgboost-sagemaker", "embed_xgboost", key)]
    a, b, _, _ = both(store, spark, found, purpose="forecast", kinds=["text"])
    ma, mb = a["candidates"][0]["measured"], b["candidates"][0]["measured"]
    assert a["winner"] == b["winner"] == "embed_xgboost-sagemaker"
    assert abs(ma["wapeGain"] - mb["wapeGain"]) < 1e-9
    assert abs(ma["wapeGain_low"] - mb["wapeGain_low"]) < 0.02


def test_the_big_path_fails_bad_scores_and_leaks_with_the_same_words(spark: SparkSession) -> None:
    df, store = binary_table(), Store()
    store.add_export(df)
    key = store.add_scores("ex", df, binary_scores(df["label"].to_numpy(), 1.5, 1))
    test = store.files[f"{key}/test.parquet"]
    store.files[f"{key}/test.parquet"] = test.iloc[5:].assign(
        raw=lambda d: d["raw"].where(d.index % 50 != 0, np.inf)
    )
    a, b, _, _ = both(store, spark, [cand("e", "embed_xgboost", key)])
    assert a["candidates"][0]["reason"] == b["candidates"][0]["reason"]
    perfect = pd.DataFrame({"raw": df["label"].to_numpy(float) * 10})
    leaky = df.assign(bytes=df["label"] * 50_000.0 + df["bytes"] / 100)
    store = Store()
    store.add_export(leaky)
    found = [cand("e", "embed_xgboost", store.add_scores("ex", leaky, perfect))]
    a, b, _, _ = both(store, spark, found)
    assert "leak" in b["candidates"][0]["reason"]
    assert (
        a["candidates"][0]["reason"].split(" AUC ")[0]
        == b["candidates"][0]["reason"].split(" AUC ")[0]
    )
    moved = df.copy()
    moved.loc[moved.index[:40], "window"] = "test"
    store = Store()
    store.add_export(moved)
    key = store.add_scores("ex", moved, binary_scores(moved["label"].to_numpy(), 1.5, 1))
    a, b, _, _ = both(store, spark, [cand("e", "embed_xgboost", key)])
    assert a["refused"] == b["refused"] and b["refused"].startswith("the export does not follow")
    twice = pd.concat([df, df[df["window"] == split.TEST].head(7)])
    store = Store()
    store.add_export(twice)
    key = store.add_scores("ex", twice, binary_scores(twice["label"].to_numpy(), 1.5, 1))
    a, b, _, big = both(store, spark, [cand("e", "embed_xgboost", key)])
    assert a["refused"] == b["refused"] and "7 rows repeat a row id" in b["refused"]
    assert big.manifest["splitCheck"]["repeatedRowIds"] == 7


def test_the_sorted_pass_measures_match_the_per_row_ones(spark: SparkSession) -> None:
    rng = np.random.default_rng(3)
    s = np.round(rng.normal(0, 1, 3000), 1)
    y = (rng.random(3000) < 1 / (1 + np.exp(-2 * s))).astype(int)
    r = np.round(s + rng.normal(0, 1, 3000), 1)
    pdf = pd.DataFrame({"row_id": [f"r{i:05d}" for i in range(3000)], "s": s, "r": r, "label": y})
    df = spark.createDataFrame(pdf).repartition(3)
    hit = sf.col("label") == 1
    assert abs(judge_big.exact_auc(df, "s", hit) - score_auc_fast(s, y)) < 1e-12
    assert abs(judge_big.exact_auc(df, "s", hit, tie=1.0) - score_auc(list(s), list(y))) < 1e-12
    assert judge_big.curves(df, "s", "r", hit) == curves_of_scores(list(s), list(r), list(y))
    c = rng.random(3000)
    cdf = spark.createDataFrame(pdf.assign(c=c, _ord=np.arange(len(c)))).repartition(3)
    assert abs(judge_big.ece(cdf, "c") - measure_ece(list(c), list(y))) < 1e-12
    n = 40_000
    c = rng.random(n)
    hits = (rng.random(n) < c).astype(int)
    rows = pd.DataFrame({"row_id": [f"q{i:06d}" for i in range(n)], "c": c, "label": hits})
    big = judge_big.fit_isotonic(spark.createDataFrame(rows).repartition(3), "c", "label")
    exact = fit_isotonic(c, hits.astype(float), np.ones(n))
    gap = np.abs(np.interp(c, big["x"], big["y"]) - np.interp(c, exact["x"], exact["y"]))
    assert gap.mean() < 0.005 and gap.max() < 0.05, (gap.mean(), gap.max())


class Seen:
    """The most rows the driver pulled out of Spark at once, by toPandas or collect."""

    def __init__(self, monkeypatch: pytest.MonkeyPatch) -> None:
        self.largest = 0
        for owner, name in ((DataFrame, "toPandas"), (DataFrame, "collect"), (RDD, "collect")):
            monkeypatch.setattr(owner, name, self.counted(getattr(owner, name)))

    def counted(self, real: Any) -> Any:
        def run(obj: Any) -> Any:
            out = real(obj)
            self.largest = max(self.largest, len(out))
            return out

        return run


def grown(times: int) -> pd.DataFrame:
    df = objects({"yes": 400 * times, "no": 600 * times}, seed=11)
    df["label"] = (df["label"] == "yes").astype(int)
    return df


def test_the_big_path_pulls_no_more_rows_to_the_driver_as_the_rows_grow(
    spark: SparkSession, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr(outcome, "BINS", 10)
    largest, rows = [], []
    for times in (4, 64):
        df, store = grown(times), Store()
        store.add_export(df)
        key = store.add_scores("ex", df, binary_scores(df["label"].to_numpy(), 1.5, 1))
        manifest = {
            "kinds": ["tabular"],
            "split": {"kind": "hash", "seed": split.SEED},
            "key": "key",
            "purpose": "rank",
            "k": 20,
            "rule": {"kind": "flag", "columns": ["shape"]},
        }

        def whole(k: str) -> pd.DataFrame:
            raise AssertionError(f"the big path read {k} whole")

        def frame(k: str, store: Store = store) -> DataFrame:
            return spark.createDataFrame(store.read(k))

        inputs = judge_step.Inputs(manifest, whole, "exp", spark, read_frame=frame, cell_cap=0)
        seen = Seen(monkeypatch)
        out = judge_step.judge_all(inputs, [cand("e", "embed_xgboost", key)], DRAWS)
        largest.append(seen.largest)
        monkeypatch.undo()
        monkeypatch.setattr(outcome, "BINS", 10)
        assert out["candidates"][0]["measured"]["rank"]["k"] == 20.0
        rows.append(int((df["window"] == split.TEST).sum()))
    cells = 11 * 11 * (bins.CALIBRATION_BINS + 1)
    bound = max(cells, outcome.CALIBRATION_BLOCKS)
    assert rows[1] > 3 * bound and largest[1] <= bound, (rows, largest)


def shuffled(store: Store, seed: int) -> Store:
    out = Store()
    out.files = {k: v.sample(frac=1.0, random_state=seed) for k, v in store.files.items()}
    return out


def cards_of(
    store: Store, spark: SparkSession, found: list[dict[str, Any]], big: bool, parts: int, **m: Any
) -> Any:
    inputs = inputs_of(store, spark, **m)
    inputs.read_frame = lambda k: spark.createDataFrame(store.read(k)).repartition(parts)
    if big:
        inputs.cell_cap = 0
    out = judge_step.judge_all(inputs, [dict(c) for c in found], DRAWS)
    return out, card.build(inputs.manifest, {}, out)


@pytest.mark.parametrize("big", [False, True])
def test_shuffled_rows_give_the_same_card_numbers(spark: SparkSession, big: bool) -> None:
    df = binary_table()
    store = Store()
    store.add_export(df)
    y = df["label"].to_numpy()
    found = [
        cand("ex", "embed_xgboost", store.add_scores("ex", df, binary_scores(y, 1.5, 1).round(1))),
        cand("ft", "finetune", store.add_scores("ft", df, binary_scores(y, 1.6, 2).round(1))),
    ]
    mdf, classes = multi_table({"a": 1300, "b": 1300, "c": 1300, "d": 520, "e": 520})
    multi = Store()
    multi.add_export(mdf)
    mkey = multi.add_scores("ft", mdf, multi_scores(mdf, classes, 2.5).round(2))
    fc = df.assign(label=df["bytes"], baseline=df["bytes"] * 1.3)
    fstore = Store()
    fstore.add_export(fc)
    fkey = fstore.add_scores("f", fc, pd.DataFrame({"raw": fc["bytes"].to_numpy() * 1.02}))
    cases: list[tuple[Store, list[dict[str, Any]], dict[str, Any]]] = [
        (store, found, {}),
        (store, found, {"purpose": "rank", "k": 50}),
        (multi, [cand("finetune-sagemaker", "finetune", mkey)], {"classes": classes}),
        (fstore, [cand("f", "embed_xgboost", fkey)], {"purpose": "forecast", "kinds": ["text"]}),
    ]
    for s, f, m in cases:
        first = cards_of(s, spark, f, big, 2, **m)
        again = cards_of(shuffled(s, 3), spark, f, big, 5, **m)
        assert first[0] == again[0], m
        assert first[1] == again[1], m
