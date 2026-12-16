import json
from datetime import UTC, datetime
from typing import Any

from ceap_jobs import audit
from ceap_jobs.brain.job import RULE_VERSION, settle_champion


class Db:
    def __init__(self, items: dict[tuple[str, str], dict[str, Any]] | None = None) -> None:
        self.items = items or {}
        self.conditions: list[str] = []
        self.transactions: list[list[dict[str, Any]]] = []

    def put_item(self, **kwargs: Any) -> Any:
        item = kwargs["Item"]
        if "ConditionExpression" in kwargs:
            self.conditions.append(kwargs["ConditionExpression"])
        self.items[(item["pk"]["S"], item["sk"]["S"])] = item

    def get_item(self, **kwargs: Any) -> Any:
        key = kwargs["Key"]
        got = self.items.get((key["pk"]["S"], key["sk"]["S"]))
        return {"Item": got} if got else {}

    def delete_item(self, **kwargs: Any) -> Any:
        key = kwargs["Key"]
        self.items.pop((key["pk"]["S"], key["sk"]["S"]), None)

    def transact_write_items(self, **kwargs: Any) -> Any:
        puts = [t["Put"] for t in kwargs["TransactItems"]]
        self.transactions.append(puts)
        for put in puts:
            self.put_item(**put)


def audits(db: Db) -> list[dict[str, Any]]:
    return [
        json.loads(v["body"]["S"]) for (pk, _), v in db.items.items() if pk.startswith("AUDIT#")
    ]


def test_sort_key_matches_the_api_layout() -> None:
    at = datetime(2026, 12, 15, 14, 9, 0, 123456, tzinfo=UTC)
    assert audit.sort_key(at, "x") == "T#2026-12-15T14:09:00.123456000Z#x"
    assert audit.stage_of("ceap-dev-state") == "dev"


def test_a_new_champion_writes_one_promote_entry() -> None:
    db = Db()
    pk = {"S": "MODEL#review-writer@olist"}
    assert settle_champion(db, "ceap-dev-state", pk, 3) == 3
    assert settle_champion(db, "ceap-dev-state", pk, 3) == 3
    got = audits(db)
    assert len(got) == 1 and got[0]["verb"] == "promote" and got[0]["unit"] == "u_root"
    assert got[0]["actorKind"] == "ceap"
    assert db.conditions == ["attribute_not_exists(pk)", "attribute_not_exists(pk)"]


def test_an_entry_and_its_unit_index_item_are_one_transaction() -> None:
    db = Db()
    at = datetime(2026, 12, 16, 9, 0, tzinfo=UTC)
    obj = {"kind": "model", "id": "m", "label": "m"}
    entry = audit.record(
        db, "ceap-dev-state", at, "promote", "made v1 the champion", obj, "u_fraud"
    )
    assert entry["unit"] == "u_fraud" and len(db.transactions) == 1
    entry_put, index_put = db.transactions[0]
    sk = audit.sort_key(at, entry["id"])
    assert (
        entry_put["Item"]["pk"]["S"] == "AUDIT#dev" and entry_put["Item"]["unit"]["S"] == "u_fraud"
    )
    assert index_put["Item"]["pk"]["S"] == "AUDITIDX#u_fraud" and index_put["Item"]["sk"]["S"] == sk
    assert index_put["Item"]["ref"]["S"] == "AUDIT#dev" and "body" not in index_put["Item"]
    assert index_put["ConditionExpression"] == "attribute_not_exists(pk)"


def test_a_promote_entry_names_the_unit_the_job_runs_for() -> None:
    db = Db()
    settle_champion(db, "ceap-dev-state", {"S": "MODEL#m@paysim"}, 1, unit="u_fraud")
    assert audits(db)[0]["unit"] == "u_fraud"


def test_a_changed_rule_retires_the_champion_with_an_entry() -> None:
    pk = "MODEL#low@olist"
    db = Db(
        {
            (pk, "CHAMPION"): {"pk": {"S": pk}, "sk": {"S": "CHAMPION"}, "version": {"N": "2"}},
            (pk, "VERSION#000002"): {
                "pk": {"S": pk},
                "sk": {"S": "VERSION#000002"},
                "status": {"S": "champion"},
            },
        }
    )
    assert settle_champion(db, "ceap-dev-state", {"S": pk}, None) is None
    assert db.items[(pk, "VERSION#000002")]["status"]["S"] == "retired"
    assert [e["verb"] for e in audits(db)] == ["retire"]
    kept = Db(
        {
            (pk, "CHAMPION"): {
                "pk": {"S": pk},
                "sk": {"S": "CHAMPION"},
                "version": {"N": "2"},
                "ruleVersion": {"N": str(RULE_VERSION)},
            }
        }
    )
    assert settle_champion(kept, "t", {"S": pk}, None) == 2 and audits(kept) == []
    assert settle_champion(Db(), "t", {"S": pk}, None) is None
