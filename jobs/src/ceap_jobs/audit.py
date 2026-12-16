import json
import secrets
from datetime import datetime
from typing import Any, Protocol

ROOT_UNIT = "u_root"


class Table(Protocol):
    def transact_write_items(self, **kwargs: Any) -> Any: ...


def sort_key(at: datetime, entry_id: str) -> str:
    stamp = at.strftime("%Y-%m-%dT%H:%M:%S") + f".{at.microsecond:06d}000Z"
    return f"T#{stamp}#{entry_id}"


def new_id(at: datetime) -> str:
    return f"{int(at.timestamp() * 1000):013x}{secrets.token_hex(8)}"


def stage_of(table: str) -> str:
    return table.removeprefix("ceap-").removesuffix("-state")


def record(
    db: Table,
    table: str,
    at: datetime,
    verb: str,
    text: str,
    obj: dict[str, str],
    unit: str = ROOT_UNIT,
) -> dict[str, Any]:
    entry_id = new_id(at)
    stamp = at.strftime("%Y-%m-%dT%H:%M:%S.%fZ")
    entry = {
        "id": entry_id,
        "at": stamp,
        "unit": unit,
        "actor": "ceap",
        "actorKind": "ceap",
        "verb": verb,
        "text": text,
        "object": obj,
        "pins": [],
    }
    ref, sk = f"AUDIT#{stage_of(table)}", sort_key(at, entry_id)
    item = {
        "pk": {"S": ref},
        "sk": {"S": sk},
        "body": {"S": json.dumps(entry, sort_keys=True)},
        "unit": {"S": unit},
        "at": {"S": stamp},
    }
    index = {
        "pk": {"S": f"AUDITIDX#{unit}"},
        "sk": {"S": sk},
        "ref": {"S": ref},
        "path": {"S": f"/{unit}"},
        "at": {"S": stamp},
    }
    new = "attribute_not_exists(pk)"
    db.transact_write_items(
        TransactItems=[
            {"Put": {"TableName": table, "Item": item, "ConditionExpression": new}},
            {"Put": {"TableName": table, "Item": index, "ConditionExpression": new}},
        ]
    )
    return entry
