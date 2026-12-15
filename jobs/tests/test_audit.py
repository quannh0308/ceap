import json
from datetime import UTC, datetime
from typing import Any

from ceap_jobs import audit
from ceap_jobs.brain.job import RULE_VERSION, settle_champion


class Db:
    def __init__(self, items: dict[tuple[str, str], dict[str, Any]] | None = None) -> None:
        self.items = items or {}
        self.conditions: list[str] = []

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
    assert got[0]["actorKind"] == "ceap" and db.conditions == ["attribute_not_exists(pk)"]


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
