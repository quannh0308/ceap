"""Batch against event: the serve job's rows, codes, history items and scores, written as a golden
file that the Go event step (services/internal/models/recipefeatures) reads back and must match.
Set CEAP_UPDATE_GOLDEN=1 to write the file again after a deliberate change."""

import json
import math
import os
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

import numpy as np
import pytest
from pyspark.sql import SparkSession

from ceap_jobs.brain.generic import apply_codes, build_features, fit_codes
from ceap_jobs.deep.common import fit_isotonic
from ceap_jobs.serve import batch, trees

GOLDEN = (
    Path(__file__).resolve().parents[3]
    / "services/internal/models/recipefeatures/testdata/parity.json"
)
SPEC = {
    "dataset": "fx",
    "name": "fx-out",
    "label": {"table": "fx", "version": 1, "condition": "flag = 1"},
    "entity": {"key": "id", "time": "ts"},
    "numbers": ["price", "Odd Name"],
    "categories": ["kind", "level", "rate"],
    "amounts": ["amount"],
    "distinct": ["merchant"],
    "history": {"key": "card"},
}


def source_rows() -> list[dict[str, Any]]:
    rng = np.random.default_rng(7)
    start = datetime(2026, 1, 1, tzinfo=UTC)
    rows = []
    for i in range(600):
        card = f"c{int(rng.integers(0, 40))}"
        at = start + timedelta(seconds=int(rng.integers(0, 200 * 86400)))
        amount = None if i % 17 == 0 else round(float(rng.gamma(2, 30)), 2)
        rows.append(
            {
                "id": f"t{i:04d}",
                "card": card,
                "ts": at.replace(tzinfo=None),
                "amount": amount,
                "merchant": None if i % 13 == 0 else f"m{int(rng.integers(0, 9))}",
                "kind": ["a", "b", "c", None][int(rng.integers(0, 4))],
                "level": int(rng.integers(1, 5)),
                "rate": [0.5, 1.0, 12500000.0, 0.0001][int(rng.integers(0, 4))],
                "price": None if i % 11 == 0 else round(float(rng.normal(50, 20)), 3),
                "Odd Name": float(rng.integers(0, 3)),
                "flag": int(rng.random() < 0.3 + (0.3 if (amount or 0) > 60 else 0)),
            }
        )
    return rows


SCHEMA = (
    "id string, card string, ts timestamp, amount double, merchant string, kind string, "
    "level bigint, rate double, price double, `Odd Name` double, flag int"
)


def train_trees(pdf: Any, names: list[str]) -> bytes:
    import xgboost

    x = pdf[names].to_numpy(dtype=np.float32, na_value=np.nan)
    m = xgboost.DMatrix(x, label=pdf["label"].to_numpy(), feature_names=names)
    params = {"objective": "binary:logistic", "max_depth": 4, "eta": 0.3, "seed": 7}
    return bytes(xgboost.train(params, m, 25).save_raw("json"))


def build_golden(spark: SparkSession) -> dict[str, Any]:
    source = spark.createDataFrame([tuple(r.values()) for r in source_rows()], SCHEMA)
    rows = build_features(source, SPEC)
    codes = fit_codes(rows, SPEC)
    rows = apply_codes(rows, codes)
    names = sorted(c for c in rows.columns if c[:2] in ("r_", "c_", "t_", "h_"))
    pdf = rows.toPandas()
    raw = train_trees(pdf, names)
    e = trees.load(raw)
    score = trees.predict(e, pdf[e.features].to_numpy(dtype=np.float64, na_value=np.nan))
    calibrator = fit_isotonic(score, pdf["label"].to_numpy(dtype=float), np.ones(len(pdf)))
    manifest = {"features": names, "codes": codes}
    req = {"recipeId": "fx-out", "modelVersion": 3, "learner": "xgboost", "calibrator": calibrator}
    serving = batch.build_spec(req, manifest, "column", SPEC, source)
    serving["trees"] = "models/fx-out/3/sagemaker/trees.json"
    scored = batch.score_trees_frame(rows, e.features, raw, calibrator)
    history = {
        r["_k"]: batch.history_body(r) for r in batch.history_rows(source, serving).collect()
    }
    by_id = {r["id"]: r for r in source.collect()}
    scored_rows = sorted(scored.collect(), key=lambda r: (r["label_time"], r["entity_key"]))
    newest = {by_id[r["entity_key"]]["card"]: r["entity_key"] for r in scored_rows}
    out_rows = []
    for r in sorted(scored_rows, key=lambda r: r["entity_key"]):
        if r["entity_key"] not in set(newest.values()):
            continue
        src = by_id[r["entity_key"]]
        record = {c: batch.json_value(src[c]) for c in source.columns}
        features = {n: (float(r[n]) if finite(r[n]) else None) for n in names}
        out_rows.append(
            {"record": record, "features": features, "score": r["score"], "chance": r["chance"]}
        )
    return {
        "serving": serving,
        "trees": json.loads(raw),
        "history": history,
        "rows": out_rows,
    }


def finite(v: Any) -> bool:
    return v is not None and math.isfinite(float(v))


def normal(golden: dict[str, Any]) -> str:
    def clean(v: Any) -> Any:
        if isinstance(v, float):
            return None if not math.isfinite(v) else round(v, 12)
        if isinstance(v, dict):
            return {k: clean(x) for k, x in v.items() if k != "scoredAt"}
        if isinstance(v, list):
            return [clean(x) for x in v]
        return v

    return json.dumps(clean(golden), sort_keys=True, indent=1)


def test_the_serve_job_writes_what_the_event_step_must_match(spark: SparkSession) -> None:
    golden = build_golden(spark)
    assert len(golden["rows"]) >= 30
    assert golden["serving"]["history"]["key"] == "card"
    assert golden["serving"]["categories"]["c_level"]["type"] == "bigint"
    assert golden["serving"]["numbers"]["r_odd_name"] == "Odd Name"
    text = normal(golden)
    if os.environ.get("CEAP_UPDATE_GOLDEN") == "1":
        GOLDEN.parent.mkdir(parents=True, exist_ok=True)
        GOLDEN.write_text(text + "\n")
    assert GOLDEN.exists(), "run with CEAP_UPDATE_GOLDEN=1 to write the golden file"
    assert json.loads(GOLDEN.read_text()) == json.loads(text)


def test_the_numpy_trees_score_as_xgboost_does(spark: SparkSession) -> None:
    import xgboost

    rng = np.random.default_rng(3)
    x = rng.normal(size=(400, 5)).astype(np.float32)
    x[rng.random(x.shape) < 0.1] = np.nan
    y = (np.nan_to_num(x[:, 0]) + rng.normal(scale=0.5, size=400) > 0).astype(int)
    names = [f"r_{i}" for i in range(5)]
    b = xgboost.train(
        {"objective": "binary:logistic", "max_depth": 5, "seed": 1},
        xgboost.DMatrix(x, label=y, feature_names=names),
        40,
    )
    e = trees.load(bytes(b.save_raw("json")))
    ours = trees.predict(e, x.astype(np.float64))
    theirs = b.inplace_predict(x)
    assert np.max(np.abs(ours - theirs)) < 1e-6


def test_a_multi_class_trees_file_is_refused() -> None:
    doc = {"learner": {"learner_model_param": {"num_class": "3", "base_score": "5E-1"}}}
    with pytest.raises(trees.TreesError, match="multi-class"):
        trees.load(json.dumps(doc).encode())


def test_history_keeps_the_newest_rows_and_marks_the_cut() -> None:
    rows = [{"t": float(i), "a": [{"n": "amount", "v": 1.0}], "d": None} for i in range(1005)]
    body = batch.history_body({"rows": rows, "before": None})
    assert len(body["rows"]) == batch.HISTORY_ROWS
    assert body["cut"] is True
    assert body["before"] == 4.0
    assert body["rows"][0]["t"] == 5.0


def test_a_transform_name_fits_sagemaker() -> None:
    name = batch.transform_name("dev", "a-very-long-recipe-id-" * 3, 12, "r-01ABC")
    assert len(name) <= 63
    assert "-v12-" in name


def test_an_event_label_serves_every_feature_from_the_stored_row() -> None:
    req = {"recipeId": "r", "modelVersion": 2, "learner": "xgboost"}
    spec = batch.build_spec(req, {"features": ["r_price", "r_past_orders"]}, "event", {}, None)
    assert spec["stored"] == ["r_price", "r_past_orders"]
    assert spec["storedBy"] == "entity"
    assert "entityColumns" not in spec
    planned = batch.build_spec(
        req, {"features": ["r_price"]}, "event", {"plan": {"orders": {"key": "invoice"}}}, None
    )
    assert planned["entityColumns"] == [{"column": "invoice", "type": "string"}]
    assert spec["online"] == "FEATURES#recipe:r@2"
    assert "numbers" not in spec


def test_online_items_keep_only_finite_numbers_and_expire() -> None:
    item = batch.row_item("pk", "order-1", {"a": 1.5, "b": float("nan"), "c": None}, 99)
    assert item["features"]["M"] == {"a": {"N": "1.5"}}
    assert item["sk"]["S"] == "ROW#order-1"
    assert item["ttl"]["N"] == "99"
    hist = batch.history_item("pk", "k", {"rows": [{"t": 1.0}]}, 99)
    assert json.loads(hist["rows"]["S"]) == {"rows": [{"t": 1.0}]}


def test_record_values_read_as_an_event_carries_them() -> None:
    from datetime import date
    from decimal import Decimal

    assert batch.json_value(datetime(2026, 1, 2, 3, 4, 5)) == "2026-01-02 03:04:05"
    assert batch.json_value(date(2026, 1, 2)) == "2026-01-02"
    assert batch.json_value(float("inf")) is None
    assert batch.json_value(Decimal("1.5")) == 1.5
    assert batch.json_value("x") == "x"


def test_a_label_kind_the_serve_job_cannot_build_is_refused() -> None:
    from ceap_jobs.blocks.run import BlockError

    assert batch.label_kind({"compiled": {"brain": {"x": 1}}}) == "column"
    assert batch.label_kind({"compiled": {"plan": {"x": 1}}}) == "event"
    with pytest.raises(BlockError, match="column or event label"):
        batch.label_kind({"compiled": {"forecast": {}}})
    with pytest.raises(BlockError, match="text column"):
        batch.text_columns({"media": [{"column": "img", "inputKind": "image"}]})
    assert batch.text_columns({"media": [{"column": "body", "inputKind": "text"}]}) == ["body"]


class FakeSageMaker:
    def __init__(self, states: list[str]) -> None:
        self.states = states
        self.created: list[dict[str, Any]] = []

    def create_transform_job(self, **kwargs: Any) -> None:
        self.created.append(kwargs)

    def describe_transform_job(self, TransformJobName: str) -> dict[str, Any]:  # noqa: N803
        return {"TransformJobStatus": self.states.pop(0)}


def test_a_transform_runs_on_cpu_and_waits_for_its_end(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(batch, "TRANSFORM_POLL", 0)
    sm = FakeSageMaker(["InProgress", "Completed"])
    done = batch.run_transform(sm, "ceap-dev-r-v1-abc", "bucket", "sagemaker/f/serve/r1")
    assert done["TransformJobStatus"] == "Completed"
    job = sm.created[0]
    assert job["TransformResources"] == {"InstanceType": "ml.m5.xlarge", "InstanceCount": 1}
    assert job["TransformInput"]["DataSource"]["S3DataSource"]["S3Uri"].endswith("/serve/r1/in/")


def test_a_network_reads_one_joined_text_from_its_serving_copy() -> None:
    assert batch.join_text({"a": "x", "b": None, "c": 3}, ["a", "b", "c"]) == "x\n\n3"
    assert "ModelDataSource" in batch.model_data("s3://b/sagemaker/f/serving/r/v1/")
    assert batch.model_data("s3://b/model.tar.gz") == {"ModelDataUrl": "s3://b/model.tar.gz"}
