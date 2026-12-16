import json
import pickle
from datetime import timedelta
from typing import Any

from pyspark.sql import SparkSession
from sklearn.ensemble import HistGradientBoostingClassifier  # type: ignore[import-untyped]

from ceap_jobs.brain import job as brain
from ceap_jobs.monitor import drift
from ceap_jobs.monitor import job as monitor
from tests.brain.test_brain import START, FakeS3, shop  # noqa: F401
from tests.checks.test_job import FakeDb


class Saved:
    def __init__(self, model: Any) -> None:
        self.model = model

    def __call__(self, rows: list[list[float]]) -> list[float]:
        return [float(v) for v in self.model.predict_proba(rows)[:, 1]]

    def save(self) -> bytes:
        return pickle.dumps(self.model)


def train_saved(
    x: list[list[float]], y: list[int], params: dict[str, Any]
) -> tuple[Any, dict[str, float]]:
    model = HistGradientBoostingClassifier(
        max_depth=3, random_state=int(params.get("seed", 1))
    ).fit(x, y)
    return Saved(model), {"days_to_delivery": 1.0}


def load(raw: bytes) -> Saved:
    return Saved(pickle.loads(raw))


class Db(FakeDb):
    def update_item(self, **kwargs: Any) -> None:
        key = (kwargs["Key"]["pk"]["S"], kwargs["Key"]["sk"]["S"])
        old = self.items.get(key, {"cost": {"N": "0"}, "runs": {"N": "0"}})
        c = float(old["cost"]["N"]) + float(kwargs["ExpressionAttributeValues"][":c"]["N"])
        self.items[key] = {"cost": {"N": str(c)}, "runs": {"N": str(int(old["runs"]["N"]) + 1)}}


class Events:
    def __init__(self) -> None:
        self.sent: list[Any] = []

    def put_events(self, **kwargs: Any) -> None:
        self.sent.extend(kwargs["Entries"])


def replay(plan: dict[str, Any], version: int, days: int, plant: bool = False) -> list[str]:
    r: dict[str, Any] = {
        "version": version,
        "cut": (START + timedelta(days=days)).isoformat(),
        "label": f"replayed {version}",
    }
    if plant:
        r["plant"] = {"region": "SP", "days": 15}
    return [
        "--plan",
        json.dumps(plan | {"replay": r}),
        "--state_table",
        "ceap-t-state",
        "--catalog",
        "local",
        "--artifacts_bucket",
        "b",
        "--bus_name",
        "bus",
    ]


def test_the_monitor_flags_a_planted_shift_and_scores_the_challenger(
    spark: SparkSession,
    shop: dict[str, Any],  # noqa: F811
    monkeypatch: Any,
) -> None:
    monkeypatch.setattr(drift, "MIN_RECORDS", 100)
    db, s3, events = Db(), FakeS3(), Events()
    brain.run(replay(shop, 1, 250), db, spark, train_saved, draws=20, s3=s3)
    brain.run(replay(shop, 2, 280), db, spark, train_saved, draws=20, s3=s3)
    first = monitor.run(replay(shop, 3, 330), db, spark, s3, events, draws=50, load=load)
    states = {m["ref"]: m for m in first["models"]}
    assert "low-score-risk@b_orders" in states
    body = json.loads(db.items[("HEALTH#low-score-risk@b_orders", "T#000003")]["body"]["S"])
    assert body["referenceDataVersion"] == 2 and body["replay"] == "replayed 3"
    assert body["labels"]["waiting"] >= 0 and "newestLabel" in body["labels"]
    assert body["shadow"]["table"] == "shadow_b_orders_low_score_risk"
    planted = monitor.run(
        replay(shop, 4, 360, plant=True), db, spark, s3, events, draws=50, load=load
    )
    body = json.loads(db.items[("HEALTH#low-score-risk@b_orders", "T#000004")]["body"]["S"])
    rows = {r["feature"]: r for r in body["drift"]["features"]}
    assert rows["days_to_delivery"]["state"] in ("watch", "drifted"), rows["days_to_delivery"]
    assert planted["cost"] >= 0
    gaps = json.loads(db.items[("GAPS#low-score-risk@b_orders", "T#000004")]["body"]["S"])
    assert gaps["source"] in ("new labels", "test set")
    assert gaps["examples"] > 0 and gaps["slices"] > 0
    assert gaps["decider"] == body["decider"] and gaps["testEnd"]
    assert body["gaps"]["source"] == gaps["source"]
    assert body["ladder"]["state"] in ("measured", "not_measured")
    checked = [json.loads(e["Detail"]) for e in events.sent if e["DetailType"] == "ModelChecked"]
    assert {"ref": "low-score-risk@b_orders", "dataVersion": 4} in checked
    assert (
        db.items[
            ("MONITORCOST#b_orders", next(k[1] for k in db.items if k[0] == "MONITORCOST#b_orders"))
        ]["runs"]["N"]
        == "2"
    )
    assert ("HEALTHSTATE#low-score-risk@b_orders", "STATE") in db.items


def test_the_challenger_is_prev_else_the_newest_passed_version() -> None:
    db = FakeDb()
    pk = "MODEL#m@d"
    for v, status in ((1, "champion"), (2, "rejected"), (3, "failed_checks")):
        db.items[(pk, f"VERSION#{v:06d}")] = {
            "pk": {"S": pk},
            "sk": {"S": f"VERSION#{v:06d}"},
            "status": {"S": status},
            "trust": {"S": json.dumps({"calibrator": {"method": "none"}})},
        }
        db.items[(pk, f"REF#{v:06d}")] = {
            "pk": {"S": pk},
            "sk": {"S": f"REF#{v:06d}"},
            "body": {"S": json.dumps({"modelKey": f"k{v}"})},
        }

    class Store:
        def get(self, key: str) -> bytes:
            return key.encode()

    ctx = {
        "db": db,
        "table": "t",
        "store": Store(),
        "load": lambda raw: lambda rows: [0.5] * len(rows),
    }
    assert monitor.choose_challenger(ctx, "m@d", 1) is not None
    assert monitor.choose_challenger(ctx, "m@d", 1)[0] == 2  # type: ignore[index]
    db.items[(pk, "PREV#")] = {"pk": {"S": pk}, "sk": {"S": "PREV#"}, "version": {"N": "1"}}
    assert monitor.choose_challenger(ctx, "m@d", 2)[0] == 1  # type: ignore[index]
    assert monitor.choose_challenger(ctx, "m@d", None)[0] == 1  # type: ignore[index]


def test_a_shadow_point_counts_only_labels_that_arrived_after_scoring() -> None:
    from datetime import datetime

    scored = datetime(2018, 4, 30)
    assert monitor.arrived_after((1, datetime(2018, 5, 3)), {"scored_at": scored})
    assert not monitor.arrived_after((1, datetime(2018, 4, 2)), {"scored_at": scored})
    assert not monitor.arrived_after(None, {"scored_at": scored})
    assert not monitor.arrived_after((1, datetime(2018, 5, 3)), {"scored_at": None})


def test_the_cost_counts_the_glue_start_up() -> None:
    from datetime import UTC, datetime

    db = Db()
    cost = monitor.record_cost(db, "t", "shop", 60.0, datetime(2026, 12, 16, tzinfo=UTC))
    assert cost == round(150 / 3600 * 2 * 0.44, 4)
    assert db.items[("MONITORCOST#shop", "M#2026-12")]["runs"]["N"] == "1"


def test_the_reference_is_the_champion_s_when_one_decides() -> None:
    db = FakeDb()
    pk = "MODEL#m@d"
    for v, data in ((3, 101), (5, 1), (6, 1)):
        body: dict[str, Any] = {"version": v, "dataVersion": data}
        body["decider"] = "proposal" if v == 6 else "model"
        body["replay"] = "replayed" if data > 100 else None
        db.items[(pk, f"REF#{v:06d}")] = {
            "pk": {"S": pk},
            "sk": {"S": f"REF#{v:06d}"},
            "body": {"S": json.dumps(body)},
        }
    assert monitor.pick_reference(db, "t", "m@d", 109)["version"] == 5  # type: ignore[index]
    db.items[(pk, "CHAMPION")] = {"pk": {"S": pk}, "sk": {"S": "CHAMPION"}, "version": {"N": "3"}}
    assert monitor.pick_reference(db, "t", "m@d", 109)["version"] == 3  # type: ignore[index]
    db.items[(pk, "CHAMPION")]["version"] = {"N": "5"}
    replayed = monitor.pick_reference(db, "t", "m@d", 109, replay=True)
    assert replayed["version"] == 3  # type: ignore[index]


def test_an_empty_slice_set_says_why() -> None:
    ref = {"version": 11}
    assert "goal examples" in monitor.empty_reason("goal-more-good-reviews", [], ref)
    assert monitor.empty_reason("review-writer", [], ref) == (
        "The monitor found no labels for this outcome."
    )
    assert "test set of version 11" in monitor.empty_reason("review-writer", [{"label": 1}], ref)
