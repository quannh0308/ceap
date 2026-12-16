import gzip
import json
from datetime import UTC, datetime
from typing import Any, Protocol

MODELS = "models/brain"
REF = "REF#"
PREV = "PREV#"


class Objects(Protocol):
    def put_object(self, **kwargs: Any) -> Any: ...

    def get_object(self, **kwargs: Any) -> Any: ...


class Items(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...

    def get_item(self, **kwargs: Any) -> Any: ...


def model_key(ref: str, version: int, name: str) -> str:
    return f"{MODELS}/{ref}/v{version:06d}/{name}"


class ModelStore:
    def __init__(self, s3: Objects, bucket: str) -> None:
        self.s3, self.bucket = s3, bucket

    def put(self, key: str, body: bytes) -> str:
        self.s3.put_object(Bucket=self.bucket, Key=key, Body=body)
        return key

    def get(self, key: str) -> bytes:
        body: bytes = self.s3.get_object(Bucket=self.bucket, Key=key)["Body"].read()
        return body

    def put_rows(self, key: str, rows: list[dict[str, Any]]) -> str:
        return self.put(key, gzip.compress(json.dumps(rows).encode()))

    def get_rows(self, key: str) -> list[dict[str, Any]]:
        rows: list[dict[str, Any]] = json.loads(gzip.decompress(self.get(key)))
        return rows


def ref_item(ref: str, version: int, body: dict[str, Any]) -> dict[str, Any]:
    return {
        "pk": {"S": f"MODEL#{ref}"},
        "sk": {"S": f"{REF}{version:06d}"},
        "body": {"S": json.dumps(body, sort_keys=True)},
        "at": {"S": str(body.get("builtAt", ""))},
    }


def read_ref(db: Items, table: str, ref: str, version: int) -> dict[str, Any] | None:
    key = {"pk": {"S": f"MODEL#{ref}"}, "sk": {"S": f"{REF}{version:06d}"}}
    item = db.get_item(TableName=table, Key=key).get("Item")
    return json.loads(item["body"]["S"]) if item else None


def write_prev(db: Items, table: str, pk: dict[str, str], version: int, reason: str) -> None:
    moved = datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")
    item = {
        "pk": pk,
        "sk": {"S": PREV},
        "version": {"N": str(version)},
        "movedAt": {"S": moved},
        "reason": {"S": reason},
    }
    db.put_item(TableName=table, Item=item)


def read_prev(db: Items, table: str, ref: str) -> int | None:
    key = {"pk": {"S": f"MODEL#{ref}"}, "sk": {"S": PREV}}
    item = db.get_item(TableName=table, Key=key).get("Item")
    return int(item["version"]["N"]) if item else None
