import argparse
import json
import re
from datetime import UTC, datetime
from functools import reduce
from typing import Any, Protocol

from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.names import check_dataset_id
from ceap_jobs.session import Catalog, build_session

NAMESPACE = "ceap"
SORT_KEY = "PRODUCT"
COMPLETE_FLOOR = 0.8
LOW_SCORE = 3.0
LOW_SCORE_REVIEWS = 5
FEW_PHOTOS = 1
FILTERS = ("no_review", "low_score", "few_photos", "incomplete")
COLUMN = re.compile(r"^[A-Za-z_][A-Za-z0-9_ ]{0,127}$")
PROGRAM = re.compile(r"^[a-z][a-z0-9-]{2,39}$")
SKIP_KEYS = ("dataset", "version", "columns", "done", "masked")
TABLE = re.compile(r"^(rollup|status)_[a-z][a-z0-9_]{1,39}(_product)?$")
Plan = dict[str, Any]


class StateTable(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...


def check_plan(plan: Plan) -> Plan:
    check_dataset_id(plan["dataset"])
    if not TABLE.match(plan["table"]):
        raise ValueError(f"table {plan['table']!r} is not a rollup or status table")
    for part in ("main", "lines", "orders", "people", "products", "reviews"):
        t = plan.get(part)
        if t:
            check_dataset_id(t["dataset"])
            names = [v for k, v in t.items() if k not in SKIP_KEYS and v]
            check_columns(part, [*names, *t.get("columns", [])])
    for t in plan.get("empty", []):
        check_dataset_id(t["dataset"])
        int(t["version"])
        check_columns("empty", t["columns"])
    for f in plan.get("flags", []):
        check_columns("flags", [f["name"], f["column"]])
    if not all(PROGRAM.match(p) for p in plan.get("programs", [])):
        raise ValueError("a program id in the plan is not a program id")
    return plan


def check_columns(part: str, names: list[Any]) -> None:
    for name in names:
        if not COLUMN.match(str(name)):
            raise ValueError(f"column {name!r} in the {part} plan is not a column name")


def pinned(spark: SparkSession, catalog: str, t: Plan) -> DataFrame:
    table = f"{catalog}.{NAMESPACE}.ds_{t['dataset']}"
    return spark.table(table).where(sf.col("_dataset_version") == sf.lit(int(t["version"])))


def c(name: str) -> Column:
    return sf.col(f"`{name}`")


def read_orders(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame:
    lines, orders = plan["lines"], plan.get("orders")
    if orders:
        done = c(orders["status"]).cast("string") == sf.lit(orders["done"])
        o = pinned(spark, catalog, orders).select(
            c(orders["key"]).cast("string").alias("order"),
            c(orders["person"]).cast("string").alias("buyer"),
            done.alias("done"),
        )
    else:
        o = pinned(spark, catalog, lines).select(
            c(lines["key"]).cast("string").alias("order"),
            c(lines["person"]).cast("string").alias("buyer"),
            sf.lit(True).alias("done"),
        )
    o = o.dropDuplicates(["order"])
    people = plan.get("people")
    if not people:
        return o.select("order", sf.col("buyer").alias("person"), "done")
    ids = pinned(spark, catalog, people).select(
        c(people["key"]).cast("string").alias("buyer"),
        c(people["person"]).cast("string").alias("person"),
    )
    return o.join(ids.dropDuplicates(["buyer"]), "buyer", "left").select("order", "person", "done")


def read_reviews(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame | None:
    reviews = plan.get("reviews")
    if not reviews:
        return None
    return (
        pinned(spark, catalog, reviews)
        .select(
            c(reviews["key"]).cast("string").alias("order"),
            c(reviews["score"]).cast("double").alias("score"),
        )
        .groupBy("order")
        .agg(sf.count(sf.lit(1)).alias("n"), sf.sum("score").alias("s"))
    )


def read_products(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame | None:
    products = plan.get("products")
    if not products:
        return None
    columns = products.get("columns") or []
    filled = [sf.when(c(n).isNotNull(), 1).otherwise(0) for n in columns]
    completeness = reduce(lambda a, b: a + b, filled) / len(filled) if filled else sf.lit(1.0)
    category = products.get("category")
    photos = products.get("photos")
    return (
        pinned(spark, catalog, products)
        .select(
            c(products["key"]).cast("string").alias("product"),
            (c(category).cast("string") if category else sf.lit(None).cast("string")).alias(
                "category"
            ),
            (c(photos).cast("int") if photos else sf.lit(None).cast("int")).alias("photos"),
            completeness.cast("double").alias("completeness"),
        )
        .dropDuplicates(["product"])
    )


def read_lines(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame:
    lines = plan["lines"]
    qty = c(lines["quantity"]).cast("double") if lines.get("quantity") else sf.lit(1.0)
    amount = c(lines["amount"]).cast("double") if lines.get("amount") else sf.lit(None)
    name = c(lines["name"]).cast("string") if lines.get("name") else sf.lit(None).cast("string")
    return pinned(spark, catalog, lines).select(
        c(lines["key"]).cast("string").alias("order"),
        c(lines["item"]).cast("string").alias("product"),
        sf.coalesce(qty, sf.lit(1.0)).alias("qty"),
        (amount * sf.coalesce(qty, sf.lit(1.0))).alias("value"),
        sf.trim(name).alias("name"),
    )


def name_products(lines: DataFrame) -> DataFrame:
    named = lines.where(sf.col("name").isNotNull() & (sf.col("name") != ""))
    counts = named.groupBy("product", "name").agg(sf.count(sf.lit(1)).alias("n"))
    return counts.groupBy("product").agg(
        sf.max_by("name", sf.struct(sf.col("n"), sf.col("name"))).alias("name")
    )


def join_pairs(lines: DataFrame, orders: DataFrame, reviews: DataFrame | None) -> DataFrame:
    pairs = lines.select("product", "order").distinct().join(orders, "order", "left")
    if reviews is None:
        return pairs.withColumn("n", sf.lit(None).cast("long")).withColumn("s", sf.lit(None))
    return pairs.join(reviews, "order", "left")


def build_rollup(spark: SparkSession, catalog: str, plan: Plan) -> tuple[DataFrame, DataFrame]:
    lines = read_lines(spark, catalog, plan)
    pairs = join_pairs(lines, read_orders(spark, catalog, plan), read_reviews(spark, catalog, plan))
    sales = lines.groupBy("product").agg(
        sf.sum("qty").cast("long").alias("units"), sf.sum("value").alias("revenue")
    )
    open_buyer = sf.when(sf.col("done") & sf.col("n").isNull(), sf.col("person"))
    per = pairs.groupBy("product").agg(
        sf.countDistinct("order").alias("orders"),
        sf.countDistinct("person").alias("buyers"),
        sf.coalesce(sf.sum("n"), sf.lit(0)).cast("long").alias("reviews"),
        sf.sum("s").alias("score_sum"),
        sf.countDistinct(open_buyer).alias("no_review_buyers"),
    )
    rows = sales.join(per, "product", "left").join(name_products(lines), "product", "left")
    products = read_products(spark, catalog, plan)
    if products is None:
        rows = rows.select("*", *[sf.lit(None).cast(t).alias(n) for n, t in NO_PRODUCT])
    else:
        rows = rows.join(products, "product", "left")
    return add_flags(rows, plan), pairs


NO_PRODUCT = (("category", "string"), ("photos", "int"), ("completeness", "double"))


def add_flags(rows: DataFrame, plan: Plan) -> DataFrame:
    score = sf.when(sf.col("reviews") > 0, sf.col("score_sum") / sf.col("reviews"))
    has_products = bool(plan.get("products"))
    completeness = sf.coalesce(sf.col("completeness"), sf.lit(0.0 if has_products else 1.0))
    flags = {
        "no_review": (sf.col("reviews") == 0) & sf.lit(bool(plan.get("reviews"))),
        "low_score": (score < LOW_SCORE) & (sf.col("reviews") >= LOW_SCORE_REVIEWS),
        "few_photos": sf.col("photos") <= FEW_PHOTOS,
        "incomplete": completeness < COMPLETE_FLOOR,
    }
    marks = [sf.when(cond, sf.lit(name)) for name, cond in flags.items()]
    return rows.select(
        "product",
        "category",
        "name",
        "units",
        "orders",
        "buyers",
        sf.col("revenue").cast("double").alias("revenue"),
        "reviews",
        score.cast("double").alias("score"),
        "no_review_buyers",
        "photos",
        completeness.cast("double").alias("completeness"),
        sf.filter(sf.array(*marks), lambda x: x.isNotNull()).alias("flags"),
    )


def summarize(rows: DataFrame, pairs: DataFrame) -> dict[str, int]:
    aggs = [sf.count(sf.lit(1)).alias("all")]
    aggs += [sf.sum(sf.array_contains("flags", f).cast("int")).alias(f) for f in FILTERS]
    first = rows.agg(*aggs).first()
    out = {k: int(v or 0) for k, v in (first.asDict() if first else {}).items()}
    tagged = pairs.join(rows.select("product", "flags"), "product").where(sf.col("done"))
    open_pairs = tagged.where(sf.array_contains("flags", "no_review") & sf.col("n").isNull())
    out["noReviewPeople"] = open_pairs.select("person").distinct().count()
    out["noReviewProducts"] = open_pairs.select("product").distinct().count()
    few = tagged.where(sf.array_contains("flags", "few_photos"))
    out["fewPhotoPeople"] = few.select("person").distinct().count()
    out["buyers"] = tagged.select("person").distinct().count()
    return out


def count_empty(spark: SparkSession, catalog: str, plan: Plan) -> dict[str, int]:
    out = {}
    for t in plan.get("empty", []):
        empty = reduce(lambda a, b: a | b, [c(name).isNull() for name in t["columns"]])
        out[t["dataset"]] = pinned(spark, catalog, t).where(empty).count()
    return out


def check_partitioned(spark: SparkSession, table: str) -> bool:
    return any(r["col_name"] == "Part 0" for r in spark.sql(f"DESCRIBE TABLE {table}").collect())


def write_rollup(spark: SparkSession, rows: DataFrame, table: str, key: str) -> None:
    if not spark.catalog.tableExists(table):
        rows.limit(0).writeTo(table).using("iceberg").partitionedBy(sf.bucket(1, key)).create()
    elif not check_partitioned(spark, table):
        spark.sql(f"ALTER TABLE {table} ADD PARTITION FIELD bucket(1, `{key}`)")
    have = set(spark.table(table).columns)
    for field in rows.schema.fields:
        if field.name not in have:
            kind = field.dataType.simpleString()
            spark.sql(f"ALTER TABLE {table} ADD COLUMN `{field.name}` {kind}")
    spark.sql(f"DELETE FROM {table}")
    rows.writeTo(table).append()


def build_state(
    plan: Plan, counts: dict[str, int], now: datetime, empty: dict[str, int] | None = None
) -> dict[str, Any]:
    versions = {
        t["dataset"]: int(t["version"])
        for t in (plan.get(p) for p in ("lines", "orders", "people", "products", "reviews"))
        if t
    }
    stamp = now.strftime("%Y-%m-%dT%H:%M:%SZ")
    body = {
        "status": "ready",
        "table": plan["table"],
        "versions": versions,
        "rows": counts.pop("all"),
        "filters": {f: counts.pop(f) for f in FILTERS},
        "builtAt": stamp,
        "emptyRecords": empty or {},
        "named": bool((plan.get("lines") or {}).get("name")),
        **counts,
    }
    return {
        "pk": {"S": f"ROLLUP#{plan['dataset']}"},
        "sk": {"S": SORT_KEY},
        "body": {"S": json.dumps(body, sort_keys=True)},
        "at": {"S": stamp},
    }


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-rollup")
    parser.add_argument("--plan", type=lambda v: check_plan(json.loads(v)), required=True)
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def run(argv: list[str], db: StateTable, spark: SparkSession | None = None) -> dict[str, Any]:
    args = parse_args(argv)
    plan: Plan = args.plan
    spark = spark or build_session(
        "ceap-rollup", Catalog(args.catalog, args.catalog_id, args.warehouse)
    )
    rows, pairs = build_rollup(spark, args.catalog, plan)
    rows = rows.cache()
    table = f"{args.catalog}.{NAMESPACE}.{plan['table']}"
    write_rollup(spark, rows, table, "product")
    empty = count_empty(spark, args.catalog, plan)
    item = build_state(plan, summarize(rows, pairs), datetime.now(UTC), empty)
    db.put_item(TableName=args.state_table, Item=item)
    rows.unpersist()
    result: dict[str, Any] = json.loads(item["body"]["S"])
    return result
