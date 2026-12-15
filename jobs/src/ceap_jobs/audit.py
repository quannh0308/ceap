import json
import secrets
from datetime import datetime
from typing import Any, Protocol

ROOT_UNIT = "u_root"


class Table(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...


def sort_key(at: datetime, entry_id: str) -> str:
    stamp = at.strftime("%Y-%m-%dT%H:%M:%S") + f".{at.microsecond:06d}000Z"
    return f"T#{stamp}#{entry_id}"


def new_id(at: datetime) -> str:
    return f"{int(at.timestamp() * 1000):013x}{secrets.token_hex(8)}"


def stage_of(table: str) -> str:
    return table.removeprefix("ceap-").removesuffix("-state")


def record(
    db: Table, table: str, at: datetime, verb: str, text: str, obj: dict[str, str]
) -> dict[str, Any]:
    entry_id = new_id(at)
    stamp = at.strftime("%Y-%m-%dT%H:%M:%S.%fZ")
    entry = {
        "id": entry_id,
        "at": stamp,
        "unit": ROOT_UNIT,
        "actor": "ceap",
        "actorKind": "ceap",
        "verb": verb,
        "text": text,
        "object": obj,
        "pins": [],
    }
    item = {
        "pk": {"S": f"AUDIT#{stage_of(table)}"},
        "sk": {"S": sort_key(at, entry_id)},
        "body": {"S": json.dumps(entry, sort_keys=True)},
        "unit": {"S": ROOT_UNIT},
        "at": {"S": stamp},
    }
    db.put_item(TableName=table, Item=item, ConditionExpression="attribute_not_exists(pk)")
    return entry
