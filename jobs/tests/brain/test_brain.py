import json
import random
from datetime import datetime, timedelta
from typing import Any

import numpy as np
import pytest
from hypothesis import given
from hypothesis import strategies as hs
from pyspark.sql import SparkSession
from sklearn.ensemble import HistGradientBoostingClassifier  # type: ignore[import-untyped]

from ceap_jobs.brain.bands import build_bands, chance_per_person, label_band, predict_by_band
from ceap_jobs.brain.examples import (
    FEATURES,
    build_base,
    build_examples,
    check_plan,
    example_table,
    score_table,
)
from ceap_jobs.brain.job import (
    RULE_VERSION,
    learn_one,
    learn_outcome,
    retrain_from_recipe,
    run,
    summarize_scores,
)
from ceap_jobs.brain.judge import (
    bootstrap_gap_low,
    count_top,
    find_direction,
    gain_at_top,
    judge_challenger,
    measure_calibration,
)
from ceap_jobs.trust.stats import score_auc_fast
from tests.checks.test_job import FakeDb

START = datetime(2017, 1, 1)


def write_table(
    spark: SparkSession, name: str, rows: list[tuple[Any, ...]], cols: list[str]
) -> None:
    table = f"local.ceap.ds_{name}"
    spark.sql(f"DROP TABLE IF EXISTS {table}")
    df = spark.createDataFrame(
        [(*r, v) for v in (1, 2) for r in rows], schema=[*cols, "_dataset_version"]
    )
    df.writeTo(table).using("iceberg").create()


def make_shop(n: int, seed: int = 3) -> dict[str, list[tuple[Any, ...]]]:
    rng = random.Random(seed)
    orders, reviews, people, lines = [], [], [], []
    for i in range(n):
        bought = START + timedelta(days=i * 400 / n)
        wait = rng.choice([3, 8, 30])
        delivered = bought + timedelta(days=wait)
        low = (wait == 30 and rng.random() < 0.5) or (i % 7 == 0 and rng.random() < 0.95)
        created = bought + timedelta(days=10) if wait == 30 else delivered + timedelta(days=1)
        buyer = f"c{i}"
        shipped = None if i >= n - 30 else delivered
        orders.append((f"o{i}", buyer, bought, shipped, bought + timedelta(days=12), int(low)))
        people.append((buyer, f"u{i % (n // 3)}", rng.choice(["SP", "RJ"])))
        reviews.append((f"o{i}", 1 if low else 5, "bad" if rng.random() < 0.4 else None, created))
        lines.append((f"o{i}", f"p{i % 7}", 50.0, 10.0))
    products = [(f"p{k}", f"cat{k % 3}", float(k), 100.0 * k) for k in range(7)]
    return {
        "orders": orders,
        "reviews": reviews,
        "people": people,
        "lines": lines,
        "products": products,
    }


def plan(prefix: str) -> dict[str, Any]:
    return check_plan(
        {
            "dataset": f"{prefix}_orders",
            "orders": {
                "dataset": f"{prefix}_orders",
                "version": 2,
                "key": "order_id",
                "person": "customer_id",
                "ordered": "bought",
                "delivered": "delivered",
                "estimated": "estimated",
            },
            "reviews": {
                "dataset": f"{prefix}_reviews",
                "version": 2,
                "key": "order_id",
                "score": "score",
                "text": "message",
                "created": "created",
            },
            "people": {
                "dataset": f"{prefix}_people",
                "version": 2,
                "key": "customer_id",
                "person": "unique_id",
                "region": "state",
            },
            "lines": {
                "dataset": f"{prefix}_items",
                "version": 2,
                "key": "order_id",
                "item": "product_id",
                "amount": "price",
                "freight": "freight",
            },
            "products": {
                "dataset": f"{prefix}_products",
                "version": 2,
                "key": "product_id",
                "category": "category",
                "photos": "photos",
                "description": "description",
            },
            "outcomes": [
                {"name": "low-score-risk"},
                {"name": "review-writer"},
                {"name": "repurchase"},
                {"name": "repurchase", "missing": "a buyer"},
            ],
        }
    )


@pytest.fixture(scope="module")
def shop(spark: SparkSession) -> dict[str, Any]:
    data = make_shop(1500)
    write_table(
        spark,
        "b_orders",
        data["orders"],
        ["order_id", "customer_id", "bought", "delivered", "estimated", "future_low"],
    )
    write_table(spark, "b_reviews", data["reviews"], ["order_id", "score", "message", "created"])
    write_table(spark, "b_people", data["people"], ["customer_id", "unique_id", "state"])
    write_table(spark, "b_items", data["lines"], ["order_id", "product_id", "price", "freight"])
    write_table(
        spark, "b_products", data["products"], ["product_id", "category", "photos", "description"]
    )
    return plan("b")


def train_sklearn(
    x: list[list[float]], y: list[int], params: dict[str, Any]
) -> tuple[Any, dict[str, float]]:
    seed = int(params.get("seed", 1))
    model = HistGradientBoostingClassifier(max_depth=3, random_state=seed).fit(x, y)

    def predict(rows: list[list[float]]) -> list[float]:
        return [float(v) for v in model.predict_proba(rows)[:, 1]]

    return predict, {f: float(i + 1) for i, f in enumerate(FEATURES)}


def test_examples_split_by_time_and_pin_versions(spark: SparkSession, shop: dict[str, Any]) -> None:
    base, reviews = build_base(spark, "local", shop)
    rows = build_examples(base, reviews, "low-score-risk").collect()
    assert len(rows) == 1500
    train = [r for r in rows if r["split"] == "train"]
    test = [r for r in rows if r["split"] == "test"]
    assert abs(len(train) / len(rows) - 0.8) < 0.01
    assert max(r["label_time"] for r in train) <= min(r["label_time"] for r in test)


def test_no_feature_reads_past_the_label_time(spark: SparkSession, shop: dict[str, Any]) -> None:
    base, reviews = build_base(spark, "local", shop)
    future = {
        r["order_id"]: r["future_low"] for r in spark.table("local.ceap.ds_b_orders").collect()
    }
    for outcome in ("low-score-risk", "review-writer", "repurchase"):
        rows = build_examples(base, reviews, outcome).collect()
        for f in FEATURES:
            values = [r[f] for r in rows]
            truth = np.asarray([future[r["entity_key"]] for r in rows])
            filled = np.asarray([v if v is not None else -1.0 for v in values])
            assert 0.001 < score_auc_fast(filled, truth) < 0.999, f
    rows = build_examples(base, reviews, "low-score-risk").collect()
    unknown = [r for r in rows if r["rule"] >= 1000]
    assert len(unknown) > 200 and all(r["days_to_delivery"] is None for r in unknown), (
        "delivery after the review must stay unknown"
    )


def test_low_score_rule_ranks_undelivered_orders_as_the_longest_wait(
    spark: SparkSession, shop: dict[str, Any]
) -> None:
    base, reviews = build_base(spark, "local", shop)
    rows = build_examples(base, reviews, "low-score-risk").collect()
    rule = np.asarray([r["rule"] for r in rows])
    labels = np.asarray([r["label"] for r in rows])
    assert score_auc_fast(rule, labels) > 0.5
    waits = [r["rule"] for r in rows if r["days_to_delivery"] is None]
    known = [r["rule"] for r in rows if r["days_to_delivery"] is not None]
    assert min(waits) > max(known)


def test_direction_follows_the_label_rate() -> None:
    late = [-20.0, -15.0, -10.0, -5.0, 0.0, 3.0, float("nan")] * 20
    low = [0, 0, 0, 0, 1, 1, 1] * 20
    assert find_direction(late, low) == "up"
    assert find_direction([-v for v in late], low) == "down"
    assert find_direction([1.0] * 10, [0, 1] * 5) == "mixed"
    assert find_direction([float("nan")] * 4, [0, 1] * 2) == "mixed"
    assert find_direction([0.0, 1.0, 2.0, 3.0] * 5, [1, 0, 0, 1] * 5) == "mixed"


def test_repurchase_needs_a_full_horizon(spark: SparkSession, shop: dict[str, Any]) -> None:
    base, reviews = build_base(spark, "local", shop)
    rows = build_examples(base, reviews, "repurchase").collect()
    last = START + timedelta(days=400)
    assert rows and all(r["label_time"] <= last for r in rows)
    assert sum(r["label"] for r in rows) > 0


def test_run_learns_and_records_versions(spark: SparkSession, shop: dict[str, Any]) -> None:
    db = FakeDb()
    argv = ["--plan", json.dumps(shop), "--state_table", "t", "--catalog", "local"]
    result = run(argv, db, spark, train_sklearn, draws=50)
    models = {m["name"]: m for m in result["models"]}
    low = models["low-score-risk"]
    assert low["state"] == "champion", low["reason"]
    assert low["version"] == 1 and len(low["drivers"]) == 8
    assert ("MODEL#low-score-risk@b_orders", "CHAMPION") in db.items
    assert spark.catalog.tableExists(f"local.ceap.{example_table('b_orders', 'low-score-risk')}")
    scores = spark.table(f"local.ceap.{score_table('b_orders', 'low-score-risk')}").collect()
    assert len(scores) == 1500 == low["scores"]["scored"]
    summary = low["scores"]
    assert summary["watch"] <= summary["open"] and summary["unreviewed"] == 0
    assert 0 < summary["topCut"] < 1 and summary["products"] == 7
    risk = spark.table("local.ceap.risk_b_orders_product").collect()
    assert len(risk) == 7 and all(0 <= r["risk"] <= 1 for r in risk)
    assert all(0 <= r["chance"] <= 1 and r["model_version"] == 1 for r in scores)
    parts = spark.sql(
        f"SELECT * FROM local.ceap.{score_table('b_orders', 'low-score-risk')}.partitions"
    ).count()
    assert parts == 1
    again = run(argv, db, spark, train_sklearn, draws=50)
    assert {m["name"]: m for m in again["models"]}["low-score-risk"]["version"] == 2
    rerun = spark.table(f"local.ceap.{score_table('b_orders', 'low-score-risk')}").collect()
    assert len(rerun) == 1500 and {r["model_version"] for r in rerun} == {2}
    assert result["versions"]["b_orders"] == 2
    item = db.items[("MODEL#low-score-risk@b_orders", "VERSION#000001")]
    trust = json.loads(item["trust"]["S"])
    assert trust["calibrationAfter"] <= 0.05 and trust["calibrationMethod"] == "platt"
    assert json.loads(item["recipe"]["S"])["path"] == "brain"


def test_learn_outcome_needs_labels() -> None:
    out, predict = learn_outcome([{"label": 0, "split": "train"}] * 10, train_sklearn)
    assert out["state"] == "no_labels" and predict is None


def test_check_plan_rejects_bad_names() -> None:
    p = plan("b")
    p["orders"]["key"] = "x; drop"
    with pytest.raises(ValueError):
        check_plan(p)
    with pytest.raises(ValueError):
        check_plan(plan("b") | {"outcomes": [{"name": "nope"}]})


def test_judge_rejects_a_model_no_better_than_the_rule() -> None:
    rng = random.Random(1)
    labels = [int(rng.random() < 0.2) for _ in range(500)]
    rule = [y + rng.random() for y in labels]
    j = judge_challenger(rule, rule, labels, draws=50)
    assert j.state == "rejected" and "gap" in j.reason
    better = [y * 2 + rng.random() for y in labels]
    noisy = [rng.random() for _ in labels]
    exact = [float(y) for y in labels]
    assert judge_challenger(better, noisy, labels, 50, exact).state == "champion"
    off = judge_challenger(better, noisy, labels, 50, [0.5] * len(labels))
    assert off.state == "rejected" and "calibration error" in off.reason


def test_judge_scores_a_tied_rule_at_half() -> None:
    labels = [1, 0] * 100
    j = judge_challenger([float(y) for y in labels], [0.0] * 200, labels, draws=20)
    assert j.rule_auc == pytest.approx(0.5) and j.auc == pytest.approx(1.0)


def test_judge_rejects_a_small_gain_at_top() -> None:
    labels = [1] * 50 + [0] * 450
    model = [2.0] * 50 + [float(i) / 1000 for i in range(450)]
    rule = [1.0] * 50 + [0.0] * 450
    j = judge_challenger(
        model, [r + (0.5 if i % 2 else 0) for i, r in enumerate(rule)], labels, draws=50
    )
    assert j.gain_at_top < 0.1 and j.state == "rejected"


@given(hs.lists(hs.tuples(hs.floats(0, 1), hs.integers(0, 1)), min_size=2, max_size=60))
def test_fast_auc_matches_the_plain_auc(pairs: list[tuple[float, int]]) -> None:
    scores, labels = [p[0] for p in pairs], [p[1] for p in pairs]
    pos = [s for s, y in pairs if y]
    neg = [s for s, y in pairs if not y]
    wins = sum(1.0 if p > n else 0.5 if p == n else 0.0 for p in pos for n in neg)
    want = wins / (len(pos) * len(neg)) if pos and neg else 0.5
    assert abs(score_auc_fast(np.asarray(scores), np.asarray(labels)) - want) < 1e-9


def test_gain_at_top_count_and_calibration() -> None:
    labels = [1, 0, 0, 0, 0, 0, 0, 0, 0, 0]
    assert count_top([9, 1, 1, 1, 1, 1, 1, 1, 1, 1], labels) == 1
    assert gain_at_top([1] + [0] * 9, [0] * 9 + [1], labels) == 1.0
    assert gain_at_top([0] * 10, [0] * 10, [0] * 10) == 0.0
    assert measure_calibration([0.1] * 10, labels) == pytest.approx(0.18)
    assert measure_calibration([], []) == 0.0
    assert bootstrap_gap_low([1.0, 0.0], [0.0, 1.0], [1, 0], draws=20) <= 1.0


def train_constant(
    x: list[list[float]], y: list[int], params: dict[str, Any]
) -> tuple[Any, dict[str, float]]:
    def predict(rows: list[list[float]]) -> list[float]:
        return [0.5] * len(rows)

    return predict, {FEATURES[0]: 1.0}


def test_rule_decides_when_the_model_loses(spark: SparkSession, shop: dict[str, Any]) -> None:
    pk = "MODEL#low-score-risk@b_orders"
    old = {"pk": {"S": pk}, "sk": {"S": "VERSION#000001"}, "status": {"S": "champion"}}
    pointer = {"pk": {"S": pk}, "sk": {"S": "CHAMPION"}, "version": {"N": "1"}}
    db = FakeDb({(pk, "VERSION#000001"): old, (pk, "CHAMPION"): pointer})
    argv = ["--plan", json.dumps(shop), "--state_table", "t", "--catalog", "local"]
    result = run(argv, db, spark, train_constant, draws=50)
    low = {m["name"]: m for m in result["models"]}["low-score-risk"]
    assert low["state"] == "rejected" and low["decider"] == "rule"
    assert (pk, "CHAMPION") not in db.items and low["champion"] is None
    assert db.items[(pk, "VERSION#000001")]["status"]["S"] == "retired"
    assert sum(b["examples"] for b in low["bands"]) == low["ruleExamples"]
    rates = {b["rate"] for b in low["bands"]}
    scores = spark.table(f"local.ceap.{score_table('b_orders', 'low-score-risk')}").collect()
    assert scores and {round(r["chance"], 4) for r in scores} <= rates
    assert low["scores"]["unreviewedPeople"] >= 0 and 0 <= low["scores"]["personChance"] <= 1


def test_champion_of_the_current_rule_stays(spark: SparkSession, shop: dict[str, Any]) -> None:
    pk = "MODEL#low-score-risk@b_orders"
    pointer = {"pk": {"S": pk}, "sk": {"S": "CHAMPION"}, "version": {"N": "1"}}
    db = FakeDb({(pk, "CHAMPION"): pointer | {"ruleVersion": {"N": str(RULE_VERSION)}}})
    argv = ["--plan", json.dumps(shop), "--state_table", "t", "--catalog", "local"]
    result = run(argv, db, spark, train_constant, draws=50)
    low = {m["name"]: m for m in result["models"]}["low-score-risk"]
    assert low["champion"] == 1 and (pk, "CHAMPION") in db.items


def test_bands_measure_the_rule_rate() -> None:
    rules = [1.0, 2.0, 3.0, 4.0, 1001.0, 1002.0]
    bands = build_bands("low-score-risk", rules, [0, 0, 1, 0, 1, 1], count=2)
    assert [b["label"] for b in bands][-1] == "not delivered when reviewed"
    assert bands[-1]["rate"] == 1.0 and sum(b["examples"] for b in bands) == 6
    predict = predict_by_band(bands)
    assert predict([0.0, 1500.0]) == [bands[0]["rate"], 1.0]
    assert label_band("review-writer", 0, 0) == "0 earlier written reviews"
    assert label_band("repurchase", 0, 0) == "first order"
    assert (
        label_band("repurchase", 1e6 - 30000, 1e6 - 1000)
        == "ordered before, last 1 to 30 days earlier"
    )
    odd = build_bands("low-score-risk", [2.0, 995.0, 1003.0], [0, 1, 1])
    assert [b["label"] for b in odd] == ["delivered in 2 to 2 days", "not delivered when reviewed"]
    writer = build_bands("review-writer", [0.0, 0.0, 2.0, 3.0], [0, 1, 1, 1])
    assert [(b["label"], b["rate"]) for b in writer] == [
        ("0 earlier written reviews", 0.5),
        ("2 to 3 earlier written reviews", 1.0),
    ]


@given(hs.lists(hs.floats(0, 1), min_size=1, max_size=8))
def test_person_chance_is_at_least_any_order(chances: list[float]) -> None:
    got = chance_per_person(["p"] * len(chances), chances)["p"]
    assert max(chances) - 1e-9 <= got <= 1 + 1e-9
    assert abs(got - (1 - float(np.prod([1 - c for c in chances])))) < 1e-9


def make_examples(n: int, seed: int = 11) -> list[dict[str, Any]]:
    rng = random.Random(seed)
    rows = []
    for i in range(n):
        x = {f: rng.random() for f in FEATURES}
        label = int(rng.random() < 0.15 + 0.6 * x["days_late"] * x["price"])
        split = "train" if i < n * 0.8 else "test"
        rows.append(
            x
            | {"entity_key": f"o{i}", "label_time": START + timedelta(hours=i)}
            | {"label": label, "split": split, "rule": x["days_late"] + rng.random()}
        )
    return rows


def test_retraining_from_the_recipe_gives_the_same_metrics() -> None:
    rows = make_examples(2000)
    first, predict = learn_outcome(rows, train_sklearn, 100, "low-score-risk")
    assert first["state"] in {"champion", "rejected"} and predict is not None
    shuffled = list(rows)
    random.Random(2).shuffle(shuffled)
    again = retrain_from_recipe(first["recipe"], shuffled, train_sklearn)
    for key in ("auc", "gainAtTop", "calibration", "ruleAuc", "gapLow"):
        assert abs(first[key] - again[key]) <= 1e-6, key
    assert abs(first["trust"]["brierAfter"] - again["trust"]["brierAfter"]) <= 1e-6
    recipe = first["recipe"]
    assert recipe["seed"] == 7 and recipe["classWeight"]["scalePosWeight"] > 1
    assert recipe["label"]["thresholds"] == {"LOW_SCORE": 2}
    assert "got a review" in recipe["label"]["bias"]
    split = recipe["split"]
    assert split["train"]["rows"] + split["calibration"]["rows"] + split["test"]["rows"] == 2000
    assert split["cutoff"] == split["test"]["from"]
    trust = first["trust"]
    assert trust["calibrationMethod"] == "platt" and len(trust["reliability"]) == 10
    assert set(trust["intervals"]) == {"auc", "aucGap", "gainAtTop"}
    assert first["calibration"] == trust["calibrationAfter"]


def test_a_replay_of_mostly_positives_stops_before_training() -> None:
    rows = make_examples(1000)
    for i, r in enumerate(rows):
        r["label"] = 0 if i % 77 == 0 else 1

    def refuse(*_: Any) -> Any:
        raise AssertionError("trained")

    out, predict = learn_outcome(rows, refuse, 20, "repurchase", START + timedelta(days=400))
    assert out["state"] == "failed_checks" and predict is None
    assert out["reason"].startswith("failed checks: negatives")
    assert out["trust"]["baseRate"] > 0.98 and "auc" not in out
    assert out["recipe"]["label"]["horizonDays"] == 180


def test_failed_checks_are_recorded_and_the_rule_decides(
    spark: SparkSession, shop: dict[str, Any], monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr("ceap_jobs.trust.checks.MIN_CLASS", 10**6)
    db = FakeDb()
    argv = ["--plan", json.dumps(shop), "--state_table", "t", "--catalog", "local"]
    result = run([*argv, "--code_version", "abc1234"], db, spark, train_sklearn, draws=20)
    low = {m["name"]: m for m in result["models"]}["low-score-risk"]
    assert low["state"] == "failed_checks" and low["decider"] == "rule"
    item = db.items[("MODEL#low-score-risk@b_orders", "VERSION#000001")]
    assert item["status"]["S"] == "failed_checks"
    recipe = json.loads(item["recipe"]["S"])
    assert recipe["code"]["gitSha"] == "abc1234"
    assert {d["dataset"] for d in recipe["data"]} >= {"b_orders", "b_reviews"}
    assert all(d["snapshot"].isdigit() for d in recipe["data"])
    assert json.loads(item["trust"]["S"])["checks"]
    owner = db.items[("MODEL#low-score-risk@b_orders", "OWNER")]
    assert owner["unit"]["S"] == "u_root" and owner["gsi2pk"]["S"] == "UNITOBJ#u_root"


def test_own_model_writes_the_owner_once_on_the_family_unit() -> None:
    from ceap_jobs.brain.job import own_model

    db = FakeDb()
    own_model(db, "t", "repurchase@olist_orders_full", "u_care", "2026-12-16T00:00:00Z")
    own_model(db, "t", "repurchase@olist_orders_full", "u_fraud", "2026-12-17T00:00:00Z")
    owner = db.items[("MODEL#repurchase@olist_orders_full", "OWNER")]
    assert owner["unit"]["S"] == "u_care" and owner["at"]["S"] == "2026-12-16T00:00:00Z"
    assert owner["gsi2sk"]["S"] == "MODEL#repurchase@olist_orders_full"


def test_learn_one_skips_an_outcome_another_path_learns() -> None:
    ctx = {"dataset": "paysim", "catalog": "c"}
    reason = "the isFraud column labels every transaction"
    outcome = {"name": "fraud", "pack": {"via": "app", "reason": reason}}
    got = learn_one(None, ctx, outcome, {})  # type: ignore[arg-type]
    assert got == {
        "name": "fraud",
        "state": "no_labels",
        "examples": 0,
        "positives": 0,
        "reason": reason,
    }


class FakeS3:
    def __init__(self) -> None:
        self.objects: dict[str, bytes] = {}

    def put_object(self, **kwargs: Any) -> None:
        self.objects[kwargs["Key"]] = kwargs["Body"]

    def get_object(self, **kwargs: Any) -> dict[str, Any]:
        import io

        return {"Body": io.BytesIO(self.objects[kwargs["Key"]])}


def test_the_reference_comes_from_the_scoring_records(
    spark: SparkSession, shop: dict[str, Any]
) -> None:
    db, s3 = FakeDb(), FakeS3()
    argv = ["--plan", json.dumps(shop), "--state_table", "t", "--catalog", "local"]
    result = run(
        [*argv, "--artifacts_bucket", "b", "--JOB_RUN_ID", "jr_1"],
        db,
        spark,
        train_sklearn,
        draws=20,
        s3=s3,
    )
    assert result["runId"] == "jr_1"
    item = db.items[("MODEL#low-score-risk@b_orders", "REF#000001")]
    body = json.loads(item["body"]["S"])
    ref = body["distribution"]
    examples = spark.table(f"local.ceap.{example_table('b_orders', 'low-score-risk')}")
    train = examples.where("split = 'train'").count()
    assert ref["trainRecords"] == train
    assert ref["records"] <= 1500 and ref["records"] != train
    assert set(ref["features"]) >= {"category", "region", "days_to_delivery"}
    assert set(ref["skew"]) == set(ref["features"])
    assert body["dataVersion"] == shop["orders"]["version"]
    assert body["sampleKey"] in s3.objects and "modelKey" not in body


def test_settle_champion_writes_prev_on_each_pointer_move() -> None:
    from ceap_jobs.brain.job import settle_champion

    pk = {"S": "MODEL#low-score-risk@b_orders"}
    db = FakeDb()
    settle_champion(db, "ceap-t-state", pk, 1)
    assert (pk["S"], "PREV#") not in db.items
    settle_champion(db, "ceap-t-state", pk, 2)
    assert db.items[(pk["S"], "PREV#")]["version"]["N"] == "1"
    settle_champion(db, "ceap-t-state", pk, 2)
    assert db.items[(pk["S"], "PREV#")]["version"]["N"] == "1"
    settle_champion(db, "ceap-t-state", pk, 3)
    assert db.items[(pk["S"], "PREV#")]["version"]["N"] == "2"


def test_a_replay_cut_hides_what_came_later(spark: SparkSession, shop: dict[str, Any]) -> None:
    cut = (START + timedelta(days=200)).isoformat()
    plan = check_plan(shop | {"replay": {"version": 3, "cut": cut, "label": "replayed"}})
    base, reviews = build_base(spark, "local", plan)
    assert base.agg({"ordered": "max"}).collect()[0][0] <= datetime.fromisoformat(cut)
    late = base.where(f"delivered > timestamp'{cut}'").count()
    assert late == 0
    assert reviews is not None
    assert reviews.where(f"created > timestamp'{cut}'").count() == 0


def test_the_top_cut_is_stored_unrounded(spark: SparkSession) -> None:
    chances = [0.1 + i * 0.000012345 for i in range(1000)]
    rows = spark.createDataFrame(
        [(c, True, True, False) for c in chances],
        "chance double, open boolean, delivered boolean, reviewed boolean",
    )
    cut = summarize_scores(rows)["topCut"]
    assert cut in chances
    assert cut != round(cut, 4)


def test_settle_champion_leaves_a_recipe_owned_champion_alone() -> None:
    from ceap_jobs.brain.job import settle_champion

    pk = {"S": "MODEL#repurchase@b_orders"}
    db = FakeDb()
    db.items[(pk["S"], "CHAMPION")] = {
        "pk": pk,
        "sk": {"S": "CHAMPION"},
        "version": {"N": "4"},
        "recipeCopy": {"BOOL": True},
    }
    assert settle_champion(db, "ceap-t-state", pk, 9) == 4
    assert settle_champion(db, "ceap-t-state", pk, None) == 4
    assert db.items[(pk["S"], "CHAMPION")]["version"]["N"] == "4"


def test_a_repurchase_horizon_moves_the_label_and_its_definition(spark: SparkSession) -> None:
    from ceap_jobs.brain.examples import define_repurchase, label_outcome

    day = 86400
    t0 = datetime(2011, 1, 1)
    soon, later = int(t0.timestamp()) + 40 * day, int(t0.timestamp()) + 100 * day
    rows = [
        (t0, soon, t0, t0, None, 0.0),
        (t0, later, t0, t0, None, 0.0),
        (t0 + timedelta(days=400), None, t0, t0, None, 0.0),
    ]
    schema = "ordered timestamp, next_ordered long, delivered timestamp, estimated timestamp, "
    schema += "days_since_prev double, past_orders double"
    base = spark.createDataFrame(rows, schema)
    within60 = label_outcome(base, None, "repurchase", 60).collect()
    within180 = label_outcome(base, None, "repurchase").collect()
    assert {r["next_ordered"]: r["label"] for r in within60} == {soon: 1, later: 0}
    assert {r["next_ordered"]: r["label"] for r in within180} == {soon: 1, later: 1}
    assert define_repurchase(90)["horizonDays"] == 90
    assert "within 90 days" in define_repurchase(90)["definition"]
