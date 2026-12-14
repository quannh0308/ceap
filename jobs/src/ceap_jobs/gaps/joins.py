import json
import re
from dataclasses import dataclass
from datetime import UTC, date, datetime
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.names import check_dataset_id

JOIN_NAME = re.compile(r"^[a-z][a-z0-9_]{0,30}$")
JOIN_PLACEHOLDER = re.compile(r"\{\{dataset:([a-z0-9_]+)\}\}")
RELATION_KIND = "relation"


class UnknownJoinError(ValueError):
    pass


class StateTable(Protocol):
    def get_item(self, **kwargs: Any) -> Any: ...

    def put_item(self, **kwargs: Any) -> Any: ...


@dataclass(frozen=True)
class JoinRead:
    name: str
    dataset: str
    version: int


@dataclass(frozen=True)
class Relation:
    join: JoinRead
    key: list[str]
    failing: int
    rows: int


def parse_joins(text: str) -> list[JoinRead]:
    out = []
    for entry in json.loads(text or "[]"):
        name = str(entry["name"])
        if not JOIN_NAME.match(name):
            raise ValueError(f"join name {name!r} must match {JOIN_NAME.pattern}")
        out.append(JoinRead(name, check_dataset_id(str(entry["dataset"])), int(entry["version"])))
    return out


def render_joins(sql: str, views: dict[str, str]) -> str:
    def replace(match: re.Match[str]) -> str:
        name = match.group(1)
        if name not in views:
            raise UnknownJoinError(
                f"the SQL reads {{{{dataset:{name}}}}}, which the run did not join"
            )
        return views[name]

    return JOIN_PLACEHOLDER.sub(replace, sql)


def join_view(name: str) -> str:
    return f"snapshot_join_{name}"


def base_view(base: JoinRead) -> str:
    return "snapshot_ds_" + base.dataset


def read_key(db: StateTable, table: str, dataset_id: str, version: int) -> list[str]:
    key = {"pk": {"S": f"DATASET#{dataset_id}"}, "sk": {"S": f"VERSION#{version:06d}"}}
    item = db.get_item(TableName=table, Key=key, ConsistentRead=True).get("Item") or {}
    schema = item.get("schema", {}).get("M", {})
    return [str(v.get("S", "")) for v in schema.get("entityKey", {}).get("L", [])]


def pick_join_key(
    base_key: list[str], base_cols: list[str], joined_key: list[str], joined_cols: list[str]
) -> list[str]:
    if joined_key and all(c in base_cols for c in joined_key):
        return joined_key
    if base_key and all(c in joined_cols for c in base_key):
        return base_key
    return []


def count_orphans(base: DataFrame, joined: DataFrame, key: list[str]) -> tuple[int, int]:
    left = base.select(*[sf.col(f"`{c}`").cast("string").alias(f"k{i}") for i, c in enumerate(key)])
    right = joined.select(
        *[sf.col(f"`{c}`").cast("string").alias(f"k{i}") for i, c in enumerate(key)]
    ).distinct()
    present = left.where(sf.coalesce(*[sf.col(f"k{i}").isNotNull() for i in range(len(key))]))
    names = [f"k{i}" for i in range(len(key))]
    missing = present.join(right, names, "left_anti").count()
    return missing, base.count()


def build_relation_item(base: str, version: int, r: Relation) -> dict[str, Any]:
    share = r.failing / r.rows if r.rows else 0.0
    return {
        "pk": {"S": f"FINDING#{base}#{version:06d}"},
        "sk": {"S": f"{RELATION_KIND}:{r.join.name}"},
        "kind": {"S": RELATION_KIND},
        "column": {"S": ",".join(r.key)},
        "source": {"S": RELATION_KIND},
        "joined": {"S": r.join.dataset},
        "failing": {"N": str(r.failing)},
        "rows": {"N": str(r.rows)},
        "share": {"N": f"{share:.6f}"},
        "examples": {"S": "[]"},
        "checkedAt": {"S": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")},
    }


def find_relations(
    spark: SparkSession, db: StateTable, table: str, base: JoinRead, joins: list[JoinRead]
) -> list[Relation]:
    base_df = spark.table(base_view(base))
    base_key = read_key(db, table, base.dataset, base.version)
    out = []
    for j in joins:
        joined = spark.table(join_view(j.name))
        joined_key = read_key(db, table, j.dataset, j.version)
        key = pick_join_key(base_key, base_df.columns, joined_key, joined.columns)
        if key:
            failing, rows = count_orphans(base_df, joined, key)
            out.append(Relation(j, key, failing, rows))
    return out


def write_relations(db: StateTable, table: str, base: JoinRead, relations: list[Relation]) -> None:
    for r in relations:
        db.put_item(TableName=table, Item=build_relation_item(base.dataset, base.version, r))


def snapshot_view(spark: SparkSession, source: str, read: JoinRead, run_day: date) -> str:
    rows = spark.table(source).where(
        (sf.col("_dataset_version") == sf.lit(read.version))
        & (sf.col("_ingest_day") <= sf.lit(run_day).cast("date"))
    )
    view = join_view(read.name)
    rows.createOrReplaceTempView(view)
    return view
