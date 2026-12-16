import json
import pickle
from datetime import datetime, timedelta
from typing import Any

import numpy as np
from pyspark.sql import SparkSession

from ceap_jobs.brain import job as brain
from ceap_jobs.brain import judge
from ceap_jobs.remedy import retrain
from tests.brain.test_brain import FakeS3, shop  # noqa: F401
from tests.checks.test_job import FakeDb
from tests.monitor.test_job import load, train_saved

PK = "MODEL#low-score-risk@b_orders"


class Noise:
    def predict_proba(self, rows: list[list[float]]) -> Any:
        p = np.random.default_rng(len(rows)).random(len(rows))
        return np.column_stack([1 - p, p])


def rows_over(days: int) -> list[dict[str, Any]]:
    start = datetime(2017, 1, 1)
    return [
        {"entity_key": f"o{i}", "label_time": start + timedelta(days=i), "label": i % 2}
        for i in range(days)
    ]


def test_the_test_split_shares_no_example_with_the_window_or_the_replay() -> None:
    rows, info = retrain.build_window(rows_over(400), "low-score-risk")
    test = [r for r in rows if r["split"] == "test"]
    train = [r for r in rows if r["split"] == "train"]
    assert not {r["entity_key"] for r in test} & {r["entity_key"] for r in train}
    start = datetime.strptime(info["windowFrom"], "%Y-%m-%dT%H:%M:%SZ")
    replay = [r for r in train if r["label_time"] < start]
    assert len(replay) == info["replay"] == int(219 * retrain.REPLAY_SHARE)
    assert max(r["label_time"] for r in train) < min(r["label_time"] for r in test)
    assert info["test"] == int(181 * retrain.TEST_SHARE)


def test_repurchase_keeps_a_year_window() -> None:
    _, info = retrain.build_window(rows_over(400), "repurchase")
    assert info["windowDays"] == 365 and info["replay"] == int(34 * retrain.REPLAY_SHARE)


def argv(plan: dict[str, Any], mode: str, allowed: bool = True) -> list[str]:
    outcomes = [o | {"remedy": {"mode": mode, "retrain": allowed}} for o in plan["outcomes"]]
    return [
        "--plan",
        json.dumps(plan | {"outcomes": outcomes}),
        "--state_table",
        "t",
        "--catalog",
        "local",
        "--artifacts_bucket",
        "b",
    ]


def weaken_champion(db: FakeDb, s3: FakeS3, version: int) -> None:
    ref = json.loads(db.items[(PK, f"REF#{version:06d}")]["body"]["S"])
    s3.objects[ref["modelKey"]] = pickle.dumps(Noise())


def events(db: FakeDb) -> list[dict[str, Any]]:
    return [
        json.loads(v["body"]["S"])
        for k, v in sorted(db.items.items())
        if k[0] == f"REMEDY#{PK[6:]}" and k[1].startswith("E#")
    ]


def test_the_weekly_relearn_proposes_moves_or_trains_nothing(
    spark: SparkSession,
    shop: dict[str, Any],  # noqa: F811
    monkeypatch: Any,
) -> None:
    monkeypatch.setattr(judge, "MAX_CALIBRATION", 0.2)
    db, s3 = FakeDb(), FakeS3()
    first = brain.run(argv(shop, "propose"), db, spark, train_saved, draws=50, s3=s3, load=load)
    low = {m["name"]: m for m in first["models"]}["low-score-risk"]
    assert low["state"] == "champion", low["reason"]
    weaken_champion(db, s3, 1)
    proposed = brain.run(argv(shop, "propose"), db, spark, train_saved, draws=50, s3=s3, load=load)
    low = {m["name"]: m for m in proposed["models"]}["low-score-risk"]
    assert db.items[(PK, "CHAMPION")]["version"]["N"] == "1"
    assert db.items[(PK, "VERSION#000002")]["status"]["S"] == retrain.PROPOSED, low["remedy"]
    assert low["champion"] == 1 and low["remedy"]["state"] == "proposed"
    assert low["remedy"]["gapLow"] > 0 and low["remedy"]["bar"]
    proposal = json.loads(db.items[(f"REMEDY#{PK[6:]}", "PROPOSAL#3")]["body"]["S"])
    assert proposal["version"] == 2 and proposal["state"] == "waiting"
    recipe = json.loads(db.items[(PK, "VERSION#000002")]["recipe"]["S"])
    assert recipe["window"]["windowDays"] == 180 and recipe["replayShare"] == 0.3
    capped = brain.run(
        argv(shop, "auto", False), db, spark, train_saved, draws=50, s3=s3, load=load
    )
    assert (PK, "VERSION#000003") not in db.items
    assert {m["name"]: m for m in capped["models"]}["low-score-risk"]["remedy"][
        "state"
    ] == "skipped"
    brain.run(argv(shop, "auto"), db, spark, train_saved, draws=50, s3=s3, load=load)
    assert db.items[(PK, "CHAMPION")]["version"]["N"] == "3"
    assert db.items[(PK, "PREV#")]["version"]["N"] == "1"
    state = {"forModel": 3, "version": 1, "rung": 0, "decider": "rule"}
    db.items[(f"REMEDYSTATE#{PK[6:]}", "STATE")] = {"body": {"S": json.dumps(state)}}
    off = brain.run(argv(shop, "off"), db, spark, train_saved, draws=50, s3=s3, load=load)
    assert (PK, "VERSION#000004") not in db.items
    low = {m["name"]: m for m in off["models"]}["low-score-risk"]
    assert low["decider"] == "rule" and low["override"]["rung"] == 0
    rates = {round(b["rate"], 4) for b in low["bands"]}
    scores = spark.table("local.ceap.score_b_orders_low_score_risk").collect()
    assert {round(r["chance"], 4) for r in scores} <= rates
    assert [e["action"] for e in events(db)] == ["proposed", "capped", "applied"]
