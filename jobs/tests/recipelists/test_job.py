import io
import json
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.recipelists.job import check_manifest, run, target_rows


class FakeS3:
    def __init__(self, objects: dict[str, Any]) -> None:
        self.objects = {k: json.dumps(v).encode() for k, v in objects.items()}

    def get_object(self, **kwargs: Any) -> dict[str, Any]:
        key = kwargs["Key"]
        if key not in self.objects:
            raise KeyError(f"NoSuchKey: {key}")
        return {"Body": io.BytesIO(self.objects[key])}


class FakeDb:
    def __init__(self) -> None:
        self.updates: list[dict[str, Any]] = []

    def update_item(self, **kwargs: Any) -> None:
        self.updates.append(kwargs)


def manifest(run_id: str, personal: bool) -> dict[str, Any]:
    return {
        "family": "shop",
        "recipeId": "repeat-buyers",
        "personal": personal,
        "targetsTable": "ds_shop__targets_repeat_buyers",
        "rejectsTable": "ds_shop__rejects_repeat_buyers",
        "runId": run_id,
        "listDate": "2026-12-21",
        "recipeVersion": 2,
        "modelVersion": 1,
        "trigger": "schedule",
        "unitKind": "customer",
        "practice": False,
        "listKey": f"executions/{run_id}/send/list.json",
        "rejectsKey": f"executions/{run_id}/filter/rejects.json",
    }


UNITS = [
    {"unitKey": "c1", "score": 0.9, "rank": 1, "arm": "treated", "reason": "likely to buy again"},
    {"unitKey": "c2", "score": 0.8, "rank": 2, "arm": "holdout", "reason": "likely to buy again"},
    {"unitKey": "c3", "score": 0.7, "rank": 3, "arm": "treated", "reason": "likely to buy again"},
]


def objects(run_id: str, units: list[dict[str, Any]]) -> dict[str, Any]:
    return {
        f"executions/{run_id}/send/lake.json": manifest(run_id, True),
        f"executions/{run_id}/send/list.json": {"units": units},
        f"executions/{run_id}/filter/rejects.json": {
            "units": [{"unitKey": "c9", "reason": "opted_out"}]
        },
    }


def args(run_id: str) -> list[str]:
    return [
        "--manifest_key",
        f"executions/{run_id}/send/lake.json",
        "--artifacts_bucket",
        "artifacts",
        "--state_table",
        "state",
        "--catalog",
        "local",
        "--personal_catalog",
        "localpersonal",
    ]


def test_a_person_list_lands_in_the_personal_bucket_and_a_resend_updates_its_rows(
    spark: SparkSession,
) -> None:
    db = FakeDb()
    parked = run(args("r-1"), FakeS3(objects("r-1", UNITS)), db, spark)
    assert parked["targets"].startswith("localpersonal.")
    assert (parked["treated"], parked["holdout"], parked["sent"]) == (2, 1, 0)
    sent = [dict(u) for u in UNITS]
    sent[0] |= {"sendStatus": "delivered", "sentAt": "2026-12-21T10:00:00Z"}
    sent[2] |= {"sendStatus": "failed", "dropReason": "delivery_failed"}
    again = run(args("r-1"), FakeS3(objects("r-1", sent)), db, spark)
    assert (again["treated"], again["holdout"], again["sent"]) == (2, 1, 1)
    rows = spark.table(again["targets"]).where("run_id = 'r-1'").collect()
    assert len(rows) == 3
    held = next(r for r in rows if r["arm"] == "holdout")
    assert held["sent_at"] is None and held["rank"] is None
    rejects = spark.table(again["rejects"]).where("run_id = 'r-1'").collect()
    assert [(r["unit_key"], r["reason"]) for r in rejects] == [("c9", "opted_out")]
    assert not spark.catalog.tableExists("local.ceap.ds_shop__targets_repeat_buyers")
    last = db.updates[-1]
    assert last["Key"]["sk"]["S"] == "LIST#2026-12-21#r-1"
    assert last["ExpressionAttributeValues"][":s"]["N"] == "1"


def test_a_holdout_row_never_carries_a_sent_time() -> None:
    m = manifest("r-2", False)
    rows = target_rows(m, [{"unitKey": "z", "arm": "holdout", "sentAt": "2026-12-21T10:00:00Z"}])
    assert rows[0][12] is None


def test_a_manifest_naming_another_table_is_refused() -> None:
    m = manifest("r-3", False) | {"targetsTable": "ds_shop; DROP TABLE x"}
    with pytest.raises(ValueError):
        check_manifest(m)
