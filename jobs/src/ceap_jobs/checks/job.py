import argparse
import json
import operator
import re
from dataclasses import dataclass, replace
from datetime import UTC, datetime
from functools import reduce
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.checks.plan import (
    Check,
    ColumnFacts,
    Roles,
    find_code_columns,
    find_dominant_shapes,
    flag_duplicates,
    plan_checks,
    quote,
)
from ceap_jobs.checks.predict import measure_fillable
from ceap_jobs.checks.tiers import Tiers, find_value_tiers
from ceap_jobs.names import check_dataset_id
from ceap_jobs.profile.job import SAMPLE_SUFFIX, is_exact, read_metadata
from ceap_jobs.profile.job import WEIGHT as SAMPLE_WEIGHT
from ceap_jobs.session import Catalog, build_session

NAMESPACE = "ceap"
UNSAFE_WORDS = ("select", "insert", "update", "delete", "drop", "create", "alter", "from", "join")
MAX_EXAMPLES = 5
MASK = "(personal data)"
SPLIT_KINDS = ("pattern", "non_negative")
REVERSED_SUFFIX = "#reversed"


@dataclass(frozen=True)
class Outcome:
    check: Check
    failing: int
    rows: int
    examples: list[dict[str, str]]
    newest: str | None = None
    fillable: float | None = None
    pin_sql: str | None = None
    reversed: int = 0


@dataclass(frozen=True)
class Previous:
    failing: int
    newest: str | None
    source: str = "built_in"


class StateTable(Protocol):
    def get_item(self, **kwargs: Any) -> Any: ...

    def query(self, **kwargs: Any) -> Any: ...

    def put_item(self, **kwargs: Any) -> Any: ...

    def delete_item(self, **kwargs: Any) -> Any: ...


def finding_key(dataset_id: str, version: int) -> str:
    return f"FINDING#{dataset_id}#{version:06d}"


def count_failing(
    df: DataFrame, checks: list[Check], roles: Roles
) -> tuple[int, dict[str, int], str | None]:
    aggs = [sf.count(sf.lit(1)).alias("rows")]
    for n, c in enumerate(checks):
        if c.condition is not None:
            aggs.append(sf.sum(sf.when(c.condition, 1).otherwise(0)).alias(f"c{n}"))
        if c.reversal is not None:
            aggs.append(sf.sum(sf.when(c.reversal, 1).otherwise(0)).alias(f"r{n}"))
    if roles.time_column:
        aggs.append(sf.max(quote(roles.time_column)).cast("string").alias("newest"))
    first = df.agg(*aggs).first()
    stats = first.asDict() if first else {}
    failing = {
        c.check_id: int(stats.get(f"c{n}") or 0)
        for n, c in enumerate(checks)
        if c.condition is not None
    }
    for n, c in enumerate(checks):
        if c.reversal is not None:
            failing[c.check_id + REVERSED_SUFFIX] = int(stats.get(f"r{n}") or 0)
    return int(stats.get("rows") or 0), failing, stats.get("newest")


def pick_example_columns(check: Check, roles: Roles, columns: list[str]) -> list[str]:
    wanted = [*roles.entity_key, roles.time_column or "", check.column]
    out: list[str] = []
    for name in wanted:
        if name in columns and name not in out:
            out.append(name)
    return out


def mask_row(row: dict[str, Any], personal: list[str]) -> dict[str, str]:
    return {k: MASK if k in personal else ("" if v is None else str(v)) for k, v in row.items()}


def find_examples(df: DataFrame, check: Check, roles: Roles) -> list[dict[str, str]]:
    if check.condition is None:
        return []
    names = pick_example_columns(check, roles, df.columns)
    shown = [quote(n).cast("string").alias(n) for n in names if n not in roles.personal]
    hidden = [sf.lit(None).cast("string").alias(n) for n in names if n in roles.personal]
    rows = df.where(check.condition).select(*shown, *hidden).limit(MAX_EXAMPLES).collect()
    return [mask_row({n: r[n] for n in names}, roles.personal) for r in rows]


def judge_fresh(newest: str | None, previous: Previous | None) -> int:
    if previous is None or previous.newest is None or newest is None:
        return 0
    return 1 if newest <= previous.newest else 0


def is_safe_rule(rule: str) -> bool:
    lowered = rule.lower()
    if any(token in lowered for token in (";", "--", "/*", "`")):
        return False
    words = set(re.findall(r"[a-z_]+", re.sub(r"'(?:[^']|'')*'", "", lowered)))
    return not words.intersection(UNSAFE_WORDS)


def build_proposed(item: dict[str, Any], columns: list[str]) -> Check | None:
    rule = item.get("rule", {}).get("S", "")
    kind = item.get("kind", {}).get("S", "")
    column = item.get("column", {}).get("S", "")
    if not rule or kind not in ("rule", "expected") or column not in columns:
        return None
    if not is_safe_rule(rule):
        return None
    holds = sf.coalesce(sf.expr(rule), sf.lit(False))
    condition = holds if kind == "expected" else ~holds
    return Check(item["sk"]["S"], kind, column, condition, "proposed", read_names(rule, columns))


def read_names(rule: str, columns: list[str]) -> tuple[str, ...]:
    words = re.findall(r"[A-Za-z_][A-Za-z0-9_]*", re.sub(r"'(?:[^']|'')*'", "", rule))
    return tuple(c for c in columns if c in words)


def split_explained(checks: list[Check]) -> list[Check]:
    expected = [c for c in checks if c.kind == "expected" and c.condition is not None]
    out: list[Check] = []
    used: set[str] = set()
    for c in checks:
        covers = [e for e in expected if c.kind in SPLIT_KINDS and c.column in e.names]
        if not covers or c.condition is None:
            out.append(c)
            continue
        holds = reduce(operator.or_, [e.condition for e in covers if e.condition is not None])
        out.append(Check(c.check_id, c.kind, c.column, c.condition & holds, "proposed"))
        out.append(Check(f"{c.check_id}:other", c.kind, c.column, c.condition & ~holds, c.source))
        used.update(e.check_id for e in covers)
    return [c for c in out if c.check_id not in used]


def read_accepted(db: StateTable, table: str, dataset_id: str, columns: list[str]) -> list[Check]:
    out: list[Check] = []
    kwargs: dict[str, Any] = {
        "TableName": table,
        "KeyConditionExpression": "pk = :pk",
        "ExpressionAttributeValues": {":pk": {"S": f"CHECK#{dataset_id}"}},
    }
    while True:
        page = db.query(**kwargs)
        for item in page.get("Items", []):
            check = build_proposed(item, columns)
            if check and item.get("status", {}).get("S") == "accepted":
                out.append(check)
        if not page.get("LastEvaluatedKey"):
            return out
        kwargs["ExclusiveStartKey"] = page["LastEvaluatedKey"]


def run_checks(
    df: DataFrame,
    facts: list[ColumnFacts],
    roles: Roles,
    previous: dict[str, Previous],
    proposed: list[Check] | None = None,
    full: DataFrame | None = None,
) -> list[Outcome]:
    shapes = find_dominant_shapes(df, find_code_columns(facts, roles))
    rows_hint = int((full or df).count())
    checks = split_explained(plan_checks(facts, roles, rows_hint, shapes) + list(proposed or []))
    flagged = flag_duplicates(df, roles, checks)
    counted = flag_duplicates(full, roles, checks) if full is not None else flagged
    rows, failing, newest = count_failing(counted, checks, roles)
    outcomes = []
    for c in checks:
        if c.kind == "fresh":
            outcomes.append(
                Outcome(c, judge_fresh(newest, previous.get(c.check_id)), rows, [], newest)
            )
            continue
        count = failing.get(c.check_id, 0)
        if not count:
            outcomes.append(Outcome(c, 0, rows, []))
            continue
        examples = find_examples(flagged, c, roles)
        fillable = measure_fillable(df, c, roles)
        reversed_rows = failing.get(c.check_id + REVERSED_SUFFIX, 0)
        outcomes.append(
            Outcome(c, count, rows, examples, fillable=fillable, reversed=reversed_rows)
        )
    return outcomes


def build_item(
    dataset_id: str, version: int, o: Outcome, previous: Previous | None
) -> dict[str, Any]:
    share = o.failing / o.rows if o.rows else 0.0
    item: dict[str, Any] = {
        "pk": {"S": finding_key(dataset_id, version)},
        "sk": {"S": o.check.check_id},
        "kind": {"S": o.check.kind},
        "column": {"S": o.check.column},
        "source": {"S": o.check.source},
        "failing": {"N": str(o.failing)},
        "rows": {"N": str(o.rows)},
        "share": {"N": f"{share:.6f}"},
        "examples": {"S": json.dumps(o.examples)},
        "checkedAt": {"S": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")},
    }
    if previous is not None:
        item["previous"] = {"N": str(previous.failing)}
    if o.newest is not None:
        item["newest"] = {"S": o.newest}
    if o.fillable is not None:
        item["fillable"] = {"N": f"{o.fillable:.4f}"}
    if o.pin_sql:
        item["pinSql"] = {"S": o.pin_sql}
    if o.reversed:
        item["reversed"] = {"N": str(o.reversed)}
    return item


def read_findings(db: StateTable, table: str, dataset_id: str, version: int) -> dict[str, Previous]:
    out: dict[str, Previous] = {}
    kwargs: dict[str, Any] = {
        "TableName": table,
        "KeyConditionExpression": "pk = :pk",
        "ExpressionAttributeValues": {":pk": {"S": finding_key(dataset_id, version)}},
    }
    while True:
        page = db.query(**kwargs)
        for item in page.get("Items", []):
            newest = item.get("newest", {}).get("S")
            source = item.get("source", {}).get("S") or "built_in"
            out[item["sk"]["S"]] = Previous(int(item["failing"]["N"]), newest, source)
        if not page.get("LastEvaluatedKey"):
            return out
        kwargs["ExclusiveStartKey"] = page["LastEvaluatedKey"]


def write_findings(
    db: StateTable,
    table: str,
    dataset_id: str,
    version: int,
    outcomes: list[Outcome],
    previous: dict[str, Previous],
) -> None:
    found = read_findings(db, table, dataset_id, version)
    stale = {k for k, v in found.items() if v.source in ("built_in", "proposed")}
    for o in outcomes:
        item = build_item(dataset_id, version, o, previous.get(o.check.check_id))
        db.put_item(TableName=table, Item=item)
        stale.discard(o.check.check_id)
    for check_id in stale:
        key = {"pk": {"S": finding_key(dataset_id, version)}, "sk": {"S": check_id}}
        db.delete_item(TableName=table, Key=key)


def build_tier_item(dataset_id: str, version: int, tiers: Tiers) -> dict[str, Any]:
    return {
        "pk": {"S": finding_key(dataset_id, version)},
        "sk": {"S": f"value_tier:{tiers.amount}"},
        "kind": {"S": "value_tier"},
        "column": {"S": tiers.amount},
        "source": {"S": "built_in"},
        "failing": {"N": "0"},
        "rows": {"N": str(tiers.customers)},
        "share": {"N": "0"},
        "examples": {"S": "[]"},
        "tiers": {"M": {k: {"N": str(v)} for k, v in tiers.counts.items()}},
        "checkedAt": {"S": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")},
    }


def athena_table(catalog_id: str | None, dataset_id: str) -> str:
    catalog = (catalog_id or "").partition(":")[2]
    name = f'"{NAMESPACE}"."ds_{dataset_id}"'
    return f'"{catalog}".{name}' if catalog else name


def build_pin(check: Check, table: str, version: int) -> str | None:
    col = '"' + check.column.replace('"', '""') + '"'
    where = f"_dataset_version = {int(version)}"
    if check.kind == "not_empty":
        test = f"{col} IS NULL OR trim(CAST({col} AS varchar)) = ''"
        return f"SELECT count_if({test}) AS failing FROM {table} WHERE {where}"
    if check.kind == "non_negative":
        return f"SELECT count_if({col} < 0) AS failing FROM {table} WHERE {where}"
    if check.kind == "unique_key":
        dups = f"SELECT {col} FROM {table} WHERE {where} GROUP BY {col} HAVING count(*) > 1"
        return f"SELECT count(*) AS failing FROM {table} WHERE {where} AND {col} IN ({dups})"
    return None


def add_pins(outcomes: list[Outcome], table: str, version: int) -> list[Outcome]:
    return [replace(o, pin_sql=build_pin(o.check, table, version)) for o in outcomes]


def read_list(value: dict[str, Any] | None) -> list[str]:
    return [str(v.get("S", "")) for v in (value or {}).get("L", [])]


def read_roles(db: StateTable, table: str, dataset_id: str, version: int) -> Roles:
    key = {"pk": {"S": f"DATASET#{dataset_id}"}, "sk": {"S": f"VERSION#{version:06d}"}}
    item = db.get_item(TableName=table, Key=key, ConsistentRead=True).get("Item") or {}
    schema = item.get("schema", {}).get("M", {})
    time = schema.get("timeColumn", {}).get("S") or None
    return Roles(read_list(schema.get("entityKey")), time, read_list(schema.get("piiColumns")))


def read_facts(
    spark: SparkSession, profiles: str, df: DataFrame, dataset_id: str, version: int
) -> list[ColumnFacts]:
    rows = {}
    if spark.catalog.tableExists(profiles):
        found = spark.table(profiles).where(
            (sf.col("dataset_id") == dataset_id) & (sf.col("dataset_version") == version)
        )
        rows = {r["column_name"]: r.asDict(recursive=True) for r in found.collect()}
    kinds = [(n, k) for n, k in df.dtypes if not n.startswith("_")]
    return [build_facts(n, k, rows.get(n, {})) for n, k in kinds]


def build_facts(name: str, kind: str, row: dict[str, Any]) -> ColumnFacts:
    top = [str(t.get("value") or "") for t in row.get("top_values") or []]
    mean_length = sum(len(v) for v in top) / len(top) if top else 0.0
    days = json.loads(row.get("rows_per_day") or "[]")
    return ColumnFacts(
        name,
        kind,
        int(row.get("distinct_count") or 0),
        mean_length,
        [(str(d["day"]), int(d["count"])) for d in days],
    )


def read_sample(spark: SparkSession, source: str, version: int) -> DataFrame | None:
    names = [n for n in spark.table(source).columns if not n.startswith("_")]
    meta = read_metadata(spark, source, version, names)
    if meta is None or is_exact(spark, source, meta):
        return None
    sample = spark.table(source + SAMPLE_SUFFIX).where(sf.col("_dataset_version") == version)
    return sample.drop(SAMPLE_WEIGHT)


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-checks")
    parser.add_argument("--dataset_id", type=check_dataset_id, required=True)
    parser.add_argument("--dataset_version", type=int, required=True)
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def run(argv: list[str], db: StateTable, spark: SparkSession | None = None) -> list[Outcome]:
    args = parse_args(argv)
    spark = spark or build_session(
        "ceap-checks", Catalog(args.catalog, args.catalog_id, args.warehouse)
    )
    ds, version, table = args.dataset_id, args.dataset_version, args.state_table
    source = f"{args.catalog}.{NAMESPACE}.ds_{ds}"
    full = spark.table(source).where(sf.col("_dataset_version") == version)
    df = read_sample(spark, source, version) or full
    facts = read_facts(spark, f"{args.catalog}.{NAMESPACE}.profiles", full, ds, version)
    roles = read_roles(db, table, ds, version)
    previous = read_findings(db, table, ds, version - 1) if version > 1 else {}
    columns = [n for n in full.columns if not n.startswith("_")]
    accepted = read_accepted(db, table, ds, columns)
    outcomes = run_checks(df, facts, roles, previous, accepted, full if df is not full else None)
    outcomes = add_pins(outcomes, athena_table(args.catalog_id, ds), version)
    write_findings(db, table, ds, version, outcomes, previous)
    tiers = find_value_tiers(df, facts, roles)
    if tiers:
        db.put_item(TableName=table, Item=build_tier_item(ds, version, tiers))
    return outcomes
