import io
import json
import pickle
import random
import sys
from datetime import datetime, timedelta
from typing import Any

import numpy as np
import pytest
from numpy.typing import NDArray
from pyspark import cloudpickle
from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf
from sklearn.ensemble import HistGradientBoostingClassifier  # type: ignore[import-untyped]

from ceap_jobs import learn
from ceap_jobs.brain import outcome
from ceap_jobs.brain.generic import build_features, check_spec, feature_table, list_features
from ceap_jobs.score.outcome import score_outcome, score_table
from ceap_jobs.trust.bins import average_precision, recall_at

cloudpickle.register_pickle_by_value(sys.modules[__name__])  # type: ignore[no-untyped-call]
START = datetime(2018, 1, 1)
TABLE = "o_card"


class Db:
    def __init__(self) -> None:
        self.items: dict[tuple[str, str], dict[str, Any]] = {}

    def get_item(self, **kw: Any) -> dict[str, Any]:
        item = self.items.get((kw["Key"]["pk"]["S"], kw["Key"]["sk"]["S"]))
        return {"Item": item} if item else {}

    def put_item(self, **kw: Any) -> None:
        self.items[(kw["Item"]["pk"]["S"], kw["Item"]["sk"]["S"])] = kw["Item"]

    def update_item(self, **kw: Any) -> None:
        key = (kw["Key"]["pk"]["S"], kw["Key"]["sk"]["S"])
        item = self.items.setdefault(key, dict(kw["Key"]))
        item["body"], item["at"] = (
            kw["ExpressionAttributeValues"][":b"],
            kw["ExpressionAttributeValues"][":t"],
        )

    def query(self, **kw: Any) -> dict[str, Any]:
        pk = kw["ExpressionAttributeValues"][":pk"]["S"]
        return {"Items": [v for (p, _), v in sorted(self.items.items()) if p == pk]}

    def body(self, pk: str, sk: str) -> dict[str, Any]:
        out: dict[str, Any] = json.loads(self.items[(pk, sk)]["body"]["S"])
        return out


class S3:
    def __init__(self) -> None:
        self.objects: dict[str, bytes] = {}

    def put_object(self, **kw: Any) -> None:
        self.objects[kw["Key"]] = kw["Body"]

    def get_object(self, **kw: Any) -> dict[str, Any]:
        return {"Body": io.BytesIO(self.objects[kw["Key"]])}


def make_rows(n: int, seed: int = 5) -> list[tuple[Any, ...]]:
    rng = random.Random(seed)
    rows = []
    for i in range(n):
        card = i % 40
        at = START + timedelta(minutes=i * 90)
        mcc = rng.choice([5411, 5812, 7995])
        amount = round(rng.lognormvariate(3, 0.5) * (6 if rng.random() < 0.12 else 1), 2)
        risky = amount > 60 and mcc == 7995
        fraud = int(rng.random() < (0.85 if risky else 0.22))
        rows.append(
            (
                i,
                card,
                at,
                amount,
                mcc,
                rng.randint(0, 300),
                rng.choice(["Chip", "Swipe"]),
                fraud,
                rng.randint(0, 14),
            )
        )
    return rows


COLUMNS = [
    "row_id",
    "card",
    "timestamp",
    "amount",
    "mcc",
    "merchant_id",
    "use_chip",
    "is_fraud",
    "scenario_id",
]


def write_card(spark: SparkSession, rows: list[tuple[Any, ...]], name: str = TABLE) -> None:
    table = f"local.ceap.ds_{name}"
    spark.sql(f"DROP TABLE IF EXISTS {table}")
    df = spark.createDataFrame([(*r, 1) for r in rows], schema=[*COLUMNS, "_dataset_version"])
    df.writeTo(table).using("iceberg").create()


def card_spec(name: str = TABLE) -> dict[str, Any]:
    return check_spec(
        {
            "name": f"label-{name}-is_fraud",
            "dataset": name,
            "label": {"kind": "column", "table": name, "version": 1, "condition": "is_fraud = 1"},
            "entity": {"table": name, "key": ["row_id"], "time": "timestamp"},
            "history": {"key": "card"},
            "leakage": ["scenario_id"],
            "numbers": ["amount"],
            "categories": ["use_chip", "mcc"],
            "amounts": ["amount"],
            "distinct": ["merchant_id", "mcc"],
            "rule": {
                "kind": "card",
                "columns": ["mcc"],
                "amount": "amount",
                "code": "mcc",
                "merchant": "merchant_id",
            },
        }
    )


def train_sklearn(
    x: NDArray[Any], y: NDArray[Any], w: NDArray[Any], params: dict[str, Any], names: list[str]
) -> tuple[bytes, dict[str, float]]:
    model = HistGradientBoostingClassifier(max_depth=3, max_iter=60, random_state=7).fit(
        x, y, sample_weight=w
    )
    return pickle.dumps(model), {n: float(len(names) - i) for i, n in enumerate(names)}


def load_sklearn(raw: bytes) -> Any:
    model = pickle.loads(raw)
    return lambda x: model.predict_proba(x)[:, 1]


@pytest.fixture(scope="module")
def card(spark: SparkSession) -> list[tuple[Any, ...]]:
    rows = make_rows(4_000)
    write_card(spark, rows)
    return rows


def features_of(spark: SparkSession, rows: list[tuple[Any, ...]]) -> dict[str, dict[str, Any]]:
    write_card(spark, rows, "o_leak")
    df = build_features(spark.table("local.ceap.ds_o_leak"), card_spec("o_leak"))
    return {r["entity_key"]: r.asDict() for r in df.collect()}


def test_no_feature_reads_a_future_or_same_time_row_of_the_key(spark: SparkSession) -> None:
    rows = make_rows(400)
    target = rows[200]
    before = features_of(spark, rows)[str(target[0])]
    changed = []
    for r in rows:
        later = r[1] == target[1] and r[2] > target[2]
        same = r[1] == target[1] and r[0] != target[0] and r[2] == target[2]
        changed.append((*r[:3], 9999.0, 7995, 1, r[6], 1, r[8]) if later or same else r)
    changed.append((99_999, target[1], target[2], 9999.0, 7995, 1, "Chip", 1, 0))
    after = features_of(spark, changed)[str(target[0])]
    names = [k for k in before if k[:2] in ("r_", "c_", "t_", "h_")]
    assert names and all(before[k] == after[k] for k in names), [
        k for k in names if before[k] != after[k]
    ]


def test_features_leave_out_keys_ids_raw_times_and_leakage(
    spark: SparkSession, card: list[tuple[Any, ...]]
) -> None:
    names = list_features(build_features(spark.table(f"local.ceap.ds_{TABLE}"), card_spec()))
    for banned in ("row_id", "card", "timestamp", "scenario_id", "is_fraud", "merchant_id"):
        assert not any(n.endswith("_" + banned) or n == "r_" + banned for n in names), banned
    assert (
        "h_distinct_merchant_id_1d" in names and "t_hour" in names and "h_days_since_prev" in names
    )
    with pytest.raises(ValueError, match="leakage"):
        check_spec(card_spec() | {"numbers": ["amount", "scenario_id"]})
    with pytest.raises(ValueError, match="only column"):
        check_spec(
            card_spec() | {"label": card_spec()["label"] | {"kind": "event", "match": "none"}}
        )


def windowed(spark: SparkSession) -> DataFrame:
    spec = card_spec()
    outcome.run_learn(
        {"step": "features", "spec": json.dumps(spec), "catalog": "local", "state_table": "t"},
        Db(),
        S3(),
        spark,
    )
    feat = spark.table(feature_table("local", spec))
    return feat.withColumn("window", outcome.window_of(outcome.find_cuts(feat)))


def test_the_weighted_sample_keeps_the_rate_and_the_test_window_is_never_sampled(
    spark: SparkSession, card: list[tuple[Any, ...]], monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setitem(outcome.NEGATIVE_RATIO, "first", 1)
    rows = windowed(spark)
    counts = outcome.count_windows(rows)
    pdf = outcome.add_weights(
        outcome.draw_sample(rows, counts, "first").select("label", "window").toPandas(), counts
    )
    assert set(pdf["window"]) == {"train", "calibration"}
    fit = pdf[pdf["window"] == "train"]
    full = counts["train"]["positives"] / (
        counts["train"]["positives"] + counts["train"]["negatives"]
    )
    weighted = float((fit["weight"] * fit["label"]).sum() / fit["weight"].sum())
    assert abs(weighted - full) < 0.01
    assert fit["label"].mean() > full


def test_binned_pr_auc_is_within_a_thousandth_of_the_exact_value() -> None:
    rng = np.random.default_rng(3)
    y = (rng.random(200_000) < 0.005).astype(int)
    s = rng.normal(0, 1, len(y)) + 2.5 * y
    order = np.argsort(-s)
    hits = np.cumsum(y[order])
    exact = float(np.sum(y[order] * hits / np.arange(1, len(y) + 1)) / y.sum())
    edges = np.unique(
        np.r_[
            np.quantile(s, np.arange(1, 5000) / 5000),
            np.quantile(s[y == 1], np.arange(1, 5000) / 5000),
        ]
    )
    b = np.searchsorted(edges, s, side="right")
    pos = np.bincount(b, weights=y, minlength=len(edges) + 1)[::-1]
    neg = np.bincount(b, weights=1 - y, minlength=len(edges) + 1)[::-1]
    assert abs(average_precision(pos, neg) - exact) < 0.001
    assert abs(recall_at(pos, neg) - y[order][: len(y) // 200].sum() / y.sum()) < 0.002


def test_train_xgboost_takes_weights_and_drops_scale_pos_weight(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    seen: dict[str, Any] = {}

    class Fake:
        @staticmethod
        def DMatrix(  # noqa: N802
            x: Any, label: Any = None, weight: Any = None, feature_names: Any = None
        ) -> str:
            seen["weight"] = weight
            return "m"

        @staticmethod
        def train(params: dict[str, Any], matrix: Any, rounds: int) -> Any:
            seen["params"] = params

            class B:
                def get_score(self, importance_type: str) -> dict[str, float]:
                    return {"a": 1.0}

            return B()

    monkeypatch.setitem(sys.modules, "xgboost", Fake)
    w = np.ones(3)
    learn.train_xgboost(
        np.zeros((3, 1), np.float32),
        [0, 1, 0],
        {"num_round": 5, "scale_pos_weight": 9, "eta": 0.1},
        ["a"],
        weights=w,
    )
    assert seen["weight"] is w and "scale_pos_weight" not in seen["params"]
    learn.train_xgboost([[0.0]], [1], {"num_round": 5, "scale_pos_weight": 9}, ["a"])
    assert seen["params"]["scale_pos_weight"] == 9


def run_card(spark: SparkSession, db: Db, s3: S3, mode: str) -> dict[str, Any]:
    args = {
        "step": "all",
        "mode": mode,
        "spec": json.dumps(card_spec()),
        "catalog": "local",
        "state_table": "t",
        "bucket": "b",
        "run": f"r-{mode}",
    }
    return outcome.run_learn(args, db, s3, spark, train=train_sklearn, load=load_sklearn, draws=50)


def test_a_first_model_writes_only_its_first_item_and_judges_the_full_test_window(
    spark: SparkSession, card: list[tuple[Any, ...]]
) -> None:
    db, s3 = Db(), S3()
    out = run_card(spark, db, s3, "first")
    first = db.body(f"BRAIN#{TABLE}", f"FIRST#label-{TABLE}-is_fraud#1")
    assert set(db.items) == {(f"BRAIN#{TABLE}", f"FIRST#label-{TABLE}-is_fraud#1")}
    test = first["counts"]["test"]
    assert first["testRows"] == test["positives"] + test["negatives"]
    assert first["search"] and len(first["search"]) == 1 and first["judge"]["rare"] is False
    assert first["model"]["modelUri"] == "s3://b/models/label-o_card-is_fraud/first-1/trees.json"
    assert "models/label-o_card-is_fraud/first-1/trees.json" in s3.objects
    assert out["learn"]["state"] in ("passed", "failed") and first["rule"].startswith(
        "rank average of amount"
    )
    assert first["judge"]["auc"] > first["judge"]["rule_auc"] - 0.2
    with pytest.raises(Exception, match="TABLE_OR_VIEW_NOT_FOUND"):
        spark.table(score_table("local", card_spec())).count()


def test_a_passed_full_run_becomes_the_champion_and_scores_every_row(
    spark: SparkSession, card: list[tuple[Any, ...]]
) -> None:
    db, s3 = Db(), S3()
    run_card(spark, db, s3, "full")
    body = db.body(f"BRAIN#{TABLE}", f"OUTCOME#label-{TABLE}-is_fraud")
    assert len(body["latest"]["search"]) == 8
    body["champion"] = outcome.champion_of(
        body["latest"]
        | {
            "modelUri": "s3://b/models/label-o_card-is_fraud/r-full/trees.json",
            "reference": {},
            "referenceShares": {},
            "calibrator": {"method": "isotonic", "x": [0, 1], "y": [0, 1]},
        },
        "r-full",
        "now",
        card_spec(),
    )
    outcome.put_blob(db, "t", f"BRAIN#{TABLE}", f"OUTCOME#label-{TABLE}-is_fraud", body, "now")
    got = score_outcome(spark, "local", db, "t", card_spec(), load_sklearn, "now", s3)
    assert got["scored"] == len(card) and 0 < got["alerts"] <= len(card) * 0.01
    scored = spark.table(score_table("local", card_spec()))
    assert scored.where(sf.col("alert")).count() == got["alerts"]
    assert (f"HEALTH#label-{TABLE}-is_fraud@{TABLE}", "T#000001") in db.items


def test_with_auto_train_off_only_the_window_counts_are_written(
    spark: SparkSession, card: list[tuple[Any, ...]]
) -> None:
    db, s3 = Db(), S3()
    run_card(spark, db, s3, "count")
    first = db.body(f"BRAIN#{TABLE}", f"FIRST#label-{TABLE}-is_fraud#1")
    assert first["state"] == "not_run" and first["mode"] == "count" and not s3.objects
    assert sum(w["positives"] + w["negatives"] for w in first["counts"].values()) == len(card)


def test_calibration_error_weights_each_chance_bin_by_its_rows() -> None:
    from ceap_jobs.trust.bins import Cells, calibration_error

    one = np.asarray([1.0])
    c = Cells(
        model=np.asarray([0, 1]),
        rule=np.asarray([0, 0]),
        positives=np.asarray([10.0, 5.0]),
        negatives=np.asarray([9990.0, 5.0]),
        chance=np.asarray([0.001, 0.4]),
        chance_sq=one,
        chance_bin=np.asarray([0, 1]),
    )
    assert abs(calibration_error(c, c.positives, c.negatives) - (0 + abs(4 - 5)) / 10010) < 1e-12


def test_a_model_with_auc_of_099_or_more_fails_as_too_good_to_be_true() -> None:
    judged = outcome.flag_too_good({"auc": 0.9999, "passed": True, "failed": []})
    assert judged["passed"] is False
    assert judged["failed"] == [outcome.TOO_GOOD]
    assert outcome.flag_too_good({"auc": 0.93, "passed": True, "failed": []})["passed"] is True


def test_a_kept_champion_that_reads_a_leak_or_scores_too_good_is_dropped() -> None:
    spec: Any = {"leakage": ["newbalance_orig"]}
    leaky = {"features": ["r_newbalance_orig"], "judge": {"auc": 0.9}}
    assert not outcome.champion_holds(leaky, spec)
    assert not outcome.champion_holds({"features": ["r_amount"], "judge": {"auc": 0.9999}}, spec)
    assert outcome.champion_holds({"features": ["r_amount"], "judge": {"auc": 0.95}}, spec)
