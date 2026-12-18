import io
import json
import random
import sys
import zipfile
from pathlib import Path
from typing import Any

import pytest
from pyspark import cloudpickle
from pyspark.sql import SparkSession

from ceap_jobs.brain import outcome
from ceap_jobs.brain.generic import check_spec
from ceap_jobs.slot import judge, launcher
from ceap_jobs.slot.inputs import features_input, hidden_columns, write_inputs
from ceap_jobs.slot.names import input_parts, output_part, read_slot, run_id, slot_table
from tests.brain.test_outcome import Db, load_sklearn, train_sklearn

cloudpickle.register_pickle_by_value(sys.modules[__name__])  # type: ignore[no-untyped-call]
APPS = Path(__file__).resolve().parents[3] / "apps"
TABLE = "o_pay"
COLUMNS = [
    "step",
    "type",
    "amount",
    "name_orig",
    "oldbalance_org",
    "newbalance_orig",
    "is_fraud",
    "is_flagged_fraud",
    "email",
    "email__h",
    "_dataset_version",
]
BALANCE_SQL = (
    "SELECT entity_key, label_time, CAST(amount AS DOUBLE) AS amount, "
    "CAST(oldbalance_org - amount - newbalance_orig AS DOUBLE) AS balance_error, type "
    "FROM {{input}}"
)
FUTURE_SQL = (
    "SELECT entity_key, label_time, CAST(amount AS DOUBLE) AS amount, "
    "CAST(MAX(label_time) OVER () AS DOUBLE) AS last_seen FROM {{input}}"
)


class S3:
    def __init__(self) -> None:
        self.objects: dict[str, bytes] = {}

    def put_object(self, **kw: Any) -> None:
        self.objects[f"{kw['Bucket']}/{kw['Key']}"] = kw["Body"]

    def get_object(self, **kw: Any) -> dict[str, Any]:
        return {"Body": io.BytesIO(self.objects[f"{kw['Bucket']}/{kw['Key']}"])}


def zip_app(s3: S3, app: str) -> str:
    raw = io.BytesIO()
    with zipfile.ZipFile(raw, "w") as z:
        for f in (APPS / app).rglob("*"):
            if f.is_file():
                z.write(f, f.relative_to(APPS / app))
    s3.objects[f"assets/{app}.zip"] = raw.getvalue()
    return f"s3://assets/{app}.zip"


def make_rows(n: int, seed: int = 3) -> list[tuple[Any, ...]]:
    rng = random.Random(seed)
    rows = []
    for i in range(n):
        kind = rng.choice(["TRANSFER", "CASH_OUT", "PAYMENT"])
        amount = round(rng.lognormvariate(5, 1), 2)
        old = round(amount * rng.uniform(1, 4), 2)
        fraud = int(kind != "PAYMENT" and rng.random() < 0.4)
        new = 0.0 if fraud and rng.random() < 0.8 else round(old - amount, 2)
        flag = int(fraud and rng.random() < 0.05)
        rows.append((i // 10, kind, amount, f"C{i}", old, new, fraud, flag, f"p{i}@x", f"h{i}", 1))
    return [*rows, rows[-1], rows[-2]]


@pytest.fixture(scope="module")
def pay(spark: SparkSession) -> dict[str, Any]:
    table = f"local.ceap.ds_{TABLE}"
    spark.sql(f"DROP TABLE IF EXISTS {table}")
    spark.createDataFrame(make_rows(4_000), schema=COLUMNS).writeTo(table).using("iceberg").create()
    spark.sql("CREATE NAMESPACE IF NOT EXISTS ceapslot.ceap_slot")
    return pay_spec()


def pay_spec() -> dict[str, Any]:
    return check_spec(
        {
            "name": f"label-{TABLE}-is_fraud",
            "dataset": TABLE,
            "label": {"kind": "column", "table": TABLE, "version": 1, "condition": "is_fraud = 1"},
            "entity": {"table": TABLE, "key": ["step", "name_orig"], "time": "step"},
            "leakage": [],
            "numbers": ["amount", "oldbalance_org", "newbalance_orig"],
            "categories": ["type"],
            "amounts": [],
            "distinct": [],
            "rule": {"kind": "flag", "columns": ["is_flagged_fraud"]},
        }
    )


def args_of(
    spec: dict[str, Any], step: str, slot: dict[str, Any], run: str, mode: str = "judge"
) -> dict[str, Any]:
    return {
        "step": step,
        "mode": mode,
        "spec": json.dumps(spec),
        "slot": json.dumps(slot),
        "catalog": "local",
        "state_table": "t",
        "bucket": "art",
        "run": run,
    }


def run_slot(
    spark: SparkSession, spec: dict[str, Any], app: str, stage: str, run: str, config: Any = None
) -> tuple[Db, S3, dict[str, Any]]:
    db, s3 = Db(), S3()
    slot = {"app": app, "stage": stage, "config": config or {}}
    if stage == "model":
        slot["output"] = "scores"
    learner = (train_sklearn, load_sklearn, 50)
    outcome.run_learn(args_of(spec, "slot-input", slot, run), db, s3, spark, *learner)
    entry = "model/job.py" if stage == "model" else "features/job.py"
    launch_args = {
        "app": app,
        "run": run,
        "stage": stage,
        "app_code": zip_app(s3, app),
        "entry": entry,
        "catalog": "local",
        "artifacts_bucket": "art",
        "config": json.dumps(config or {}),
    }
    launcher.launch(spark, s3, launch_args, folder=Path(f"/tmp/ceap-slot-test-{run}"))
    out = outcome.run_learn(args_of(spec, "slot-judge", slot, run), db, s3, spark, *learner)
    return db, s3, out["slot"]


def test_the_features_input_hides_the_label_raw_personal_and_ceap_columns(
    spark: SparkSession, pay: dict[str, Any]
) -> None:
    df = spark.table(f"local.ceap.ds_{TABLE}")
    hidden = hidden_columns(pay | {"leakage": ["newbalance_orig"]}, df.columns)
    assert hidden == {"is_fraud", "email", "_dataset_version", "newbalance_orig"}
    rows = features_input(df, pay)
    assert rows.columns[:2] == ["entity_key", "label_time"]
    assert "email__h" in rows.columns and "email" not in rows.columns
    assert "is_fraud" not in rows.columns and "is_flagged_fraud" in rows.columns
    first = rows.first()
    assert first is not None and first["entity_key"] == "0|C0"


def test_names_and_parts() -> None:
    assert run_id("Exec-1:ab") == "exec_1_ab"
    assert slot_table("R1", "cut2_in") == "ceapslot.ceap_slot.run_r1_cut2_in"
    assert [output_part(p) for p in input_parts("features")] == [
        "feat",
        "cut1_feat",
        "cut2_feat",
        "cut3_feat",
    ]
    assert input_parts("model") == ["fit", "test"]
    with pytest.raises(ValueError, match="stage"):
        read_slot('{"app": "abc", "stage": "clean"}')


def test_the_model_input_keeps_test_labels_in_ceap(
    spark: SparkSession, pay: dict[str, Any]
) -> None:
    written = write_inputs(spark, "local", pay, "m0", "model")
    fit = spark.table(slot_table("m0", "fit"))
    test = spark.table(slot_table("m0", "test"))
    assert {"label", "weight", "window"} <= set(fit.columns)
    assert "label" not in test.columns and "window" not in test.columns
    assert {r["window"] for r in fit.select("window").distinct().collect()} == {
        "train",
        "calibration",
    }
    assert test.count() == written["testRows"] > 0
    assert written["features"] and all(c in test.columns for c in written["features"])


def test_a_sql_features_app_is_judged_against_the_rule_and_the_default(
    spark: SparkSession, pay: dict[str, Any]
) -> None:
    db, s3, card = run_slot(spark, pay, "features-sql", "features", "f1", {"sql": BALANCE_SQL})
    assert card["leak"]["passed"] and card["leak"]["compared"] > 0
    assert len(card["leakCuts"]) == 3 and all(t >= card["cuts"][1] for t in card["leakCuts"])
    assert card["state"] in ("passed", "failed") and "prAuc" in card and "defaultPrAuc" in card
    assert card["gapLow"] <= card["gapHigh"]
    assert "r_balance_error" in card["features"]
    stored = db.body(f"BRAIN#{TABLE}", f"SLOT#label-{TABLE}-is_fraud#features-sql")
    assert stored["judgedAt"] and stored["app"] == "features-sql"
    assert "art/slot-models/features-sql/f1/report.json" in s3.objects
    if card["champion"]:
        body = db.body(f"BRAIN#{TABLE}", f"OUTCOME#label-{TABLE}-is_fraud")
        assert body["champion"]["stage"]["app"] == "features-sql"


def test_a_new_version_scores_through_a_features_app_champion(
    spark: SparkSession, pay: dict[str, Any], monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr(judge, "verdict", lambda card, vs, promotable: (True, "promoted"))
    db, s3, card = run_slot(spark, pay, "features-sql", "features", "f4", {"sql": BALANCE_SQL})
    assert card["champion"]
    body = db.body(f"BRAIN#{TABLE}", f"OUTCOME#label-{TABLE}-is_fraud")
    assert body["champion"]["stage"] == {
        "stage": "features",
        "app": "features-sql",
        "config": {"sql": BALANCE_SQL},
    }
    slot = body["champion"]["stage"]
    learner = (train_sklearn, load_sklearn, 50)
    outcome.run_learn(args_of(pay, "slot-input", slot, "s1", "score"), db, s3, spark, *learner)
    assert not spark.catalog.tableExists(slot_table("s1", "cut1_in"))
    launch_args = {
        "app": "features-sql",
        "run": "s1",
        "stage": "features",
        "mode": "score",
        "app_code": zip_app(s3, "features-sql"),
        "entry": "features/job.py",
        "catalog": "local",
        "artifacts_bucket": "art",
        "config": json.dumps(slot["config"]),
    }
    report = launcher.launch(spark, s3, launch_args, folder=Path("/tmp/ceap-slot-test-s1"))
    assert list(report["runs"]) == ["in"]
    out = outcome.run_learn(
        args_of(pay, "slot-judge", slot, "s1", "score"), db, s3, spark, *learner
    )
    scores = out["slot"]
    assert scores["scored"] > 0 and scores["dataVersion"] == 1
    assert db.body(f"BRAIN#{TABLE}", f"OUTCOME#label-{TABLE}-is_fraud")["scores"]["scored"] > 0


def test_a_features_app_that_reads_later_rows_fails_the_leak_check(
    spark: SparkSession, pay: dict[str, Any]
) -> None:
    db, _, card = run_slot(spark, pay, "features-sql", "features", "f2", {"sql": FUTURE_SQL})
    assert card["state"] == "leaked" and "last_seen" in card["reason"]
    assert ("BRAIN#" + TABLE, f"OUTCOME#label-{TABLE}-is_fraud") not in db.items


def test_an_output_with_missing_rows_breaks_the_contract(
    spark: SparkSession, pay: dict[str, Any]
) -> None:
    sql = "SELECT entity_key, label_time, amount FROM {{input}} WHERE type = 'PAYMENT'"
    _, _, card = run_slot(spark, pay, "features-sql", "features", "f3", {"sql": sql})
    assert card["state"] == "failed" and "keys miss" in card["reason"]


def test_a_model_app_gets_no_test_labels_and_ceap_computes_its_numbers(
    spark: SparkSession, pay: dict[str, Any]
) -> None:
    _, s3, card = run_slot(spark, pay, "logistic-model", "model", "m1")
    assert card["state"] in ("passed", "failed") and card["testRows"] > 0
    assert 0.5 <= card["auc"] <= 1 and "defaultAuc" in card
    assert card["champion"] is False
    assert card["appReport"]["examples"] > 0


def test_the_output_check_refuses_other_types_and_kept_names(spark: SparkSession) -> None:
    rows = spark.createDataFrame([("a", 1.0)], "entity_key string, label_time double")
    bad = spark.createDataFrame(
        [("a", 1.0, [1], 0.5)], "entity_key string, label_time double, xs array<int>, label double"
    )
    problems = judge.check_output(bad, rows)
    assert "xs (array<int>)" in problems[0] and "label (a name CEAP keeps)" in problems[0]
    assert judge.check_output(rows.select("label_time"), rows)[0].startswith("the output needs")
    assert judge.same_value(1.0, 1.0 + 1e-12) and not judge.same_value(1.0, None)
    assert judge.same_value(float("nan"), float("nan")) and judge.same_value("x", "x")


def test_the_launcher_refuses_an_archive_path_outside_its_folder(tmp_path: Path) -> None:
    s3, raw = S3(), io.BytesIO()
    with zipfile.ZipFile(raw, "w") as z:
        z.writestr("../evil.py", "x = 1")
    s3.objects["a/b.zip"] = raw.getvalue()
    with pytest.raises(ValueError, match="outside"):
        launcher.unpack(s3, "s3://a/b.zip", tmp_path / "app")
    with pytest.raises(ValueError, match="no entry"):
        launcher.load_entry(tmp_path, "features/missing.py")


def test_a_key_two_rows_share_pairs_no_features(spark: SparkSession) -> None:
    from ceap_jobs.slot.judge import pair_rows

    base = spark.createDataFrame(
        [("a", 1, 1), ("b", 1, 0), ("b", 1, 1)], ["entity_key", "label_time", "label"]
    )
    feats = spark.createDataFrame(
        [("a", 1, 0.5), ("b", 1, 0.1), ("b", 1, 0.2)], ["entity_key", "label_time", "r_x"]
    )
    rows = pair_rows(base, feats).collect()
    assert [(r.entity_key, r.r_x) for r in rows] == [("a", 0.5)]
