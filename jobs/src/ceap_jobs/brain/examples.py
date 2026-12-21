import re
from datetime import datetime
from typing import Any

from pyspark.sql import Column, DataFrame, SparkSession, Window
from pyspark.sql import functions as sf

from ceap_jobs.brain.goal import check_goal, is_goal, label_goal
from ceap_jobs.names import check_dataset_id

NAMESPACE = "ceap"
DAY = 86400
REPURCHASE_DAYS = 180
LOW_SCORE = 2
UNDELIVERED = 1000.0
OPEN_DAYS = 60
TOP_SHARE = 0.1
TRAIN_SHARE = 0.8
CALIBRATION_SHARE = 0.15
OUTCOMES = ("low-score-risk", "review-writer", "repurchase")
COLUMN = re.compile(r"^[A-Za-z_][A-Za-z0-9_ ]{0,127}$")
SKIP = ("dataset", "version")
FEATURES = (
    "days_to_delivery",
    "days_late",
    "freight_share",
    "item_count",
    "price",
    "category_code",
    "photos",
    "description_length",
    "region_code",
    "past_orders",
    "past_reviews",
    "past_written",
    "days_since_prev",
)
FEATURE_NAMES = {
    "days_to_delivery": "Days from purchase to delivery",
    "days_late": "Days late against the promised date",
    "freight_share": "Freight as a share of the price",
    "item_count": "Items in the order",
    "price": "Order price",
    "category_code": "Product category",
    "photos": "Product photos",
    "description_length": "Product description length",
    "region_code": "Buyer region",
    "past_orders": "Buyer's earlier orders",
    "past_reviews": "Buyer's earlier reviews",
    "past_written": "Buyer's earlier written reviews",
    "days_since_prev": "Days since the buyer's last order",
}
RULE_NAMES = {
    "low-score-risk": "days from purchase to delivery, undelivered orders first",
    "review-writer": "the buyer's earlier written reviews",
    "repurchase": "days since the buyer's last order, most recent first",
}
LABEL_DEFINITIONS: dict[str, dict[str, Any]] = {
    "low-score-risk": {
        "definition": f"the order's first review has a score of {LOW_SCORE} or less",
        "thresholds": {"LOW_SCORE": LOW_SCORE},
        "bias": "trains on orders that got a review; scores open orders, which have none yet",
    },
    "review-writer": {
        "definition": "the order's first review has text",
        "thresholds": {},
        "bias": "trains on reviewed orders; scores delivered orders without a review",
    },
}


def define_repurchase(days: int = REPURCHASE_DAYS) -> dict[str, Any]:
    """The repurchase label within a horizon; a recipe names its own, 180 days by default."""
    return {
        "definition": f"the buyer orders again within {days} days",
        "thresholds": {"REPURCHASE_DAYS": days},
        "horizonDays": days,
        "bias": f"orders from the last {days} days have no label yet and are left out",
    }


LABEL_DEFINITIONS["repurchase"] = define_repurchase()
SPLIT_RULE = (
    f"time-based split: the oldest {TRAIN_SHARE:.0%} of examples by label time train, "
    f"the newest {1 - TRAIN_SHARE:.0%} are the test set; the newest {CALIBRATION_SHARE:.0%} "
    "of the train split fit the calibration"
)
Plan = dict[str, Any]


def check_plan(plan: Plan) -> Plan:
    check_dataset_id(plan["dataset"])
    for part in ("orders", "reviews", "people", "lines", "products"):
        t = plan.get(part)
        if not t:
            continue
        check_dataset_id(t["dataset"])
        int(t["version"])
        for k, v in t.items():
            if k not in SKIP and v and not COLUMN.match(str(v)):
                raise ValueError(f"column {v!r} in the {part} plan is not a column name")
    check_replay(plan.get("replay"))
    for o in plan.get("outcomes", []):
        if is_goal(o["name"]):
            check_goal(o)
        elif o["name"] not in OUTCOMES:
            raise ValueError(f"outcome {o['name']!r} is not known")
    return plan


def check_replay(replay: Plan | None) -> None:
    if not replay:
        return
    int(replay["version"])
    datetime.fromisoformat(str(replay["cut"]))
    plant = replay.get("plant")
    if plant:
        int(plant["days"])
        if not COLUMN.match(str(plant["region"])):
            raise ValueError("the planted region is not a plain value")


def example_table(dataset: str, outcome: str) -> str:
    return f"brain_{dataset}_{outcome.replace('-', '_')}"


def c(name: str) -> Column:
    return sf.col(f"`{name}`")


def read_cut(plan: Plan) -> Any:
    replay = plan.get("replay") or {}
    return replay.get("cut")


def pinned(spark: SparkSession, catalog: str, t: Plan) -> DataFrame:
    table = f"{catalog}.{NAMESPACE}.ds_{t['dataset']}"
    return spark.table(table).where(sf.col("_dataset_version") == sf.lit(int(t["version"])))


def optional(t: Plan, name: str, kind: str) -> Column:
    return c(t[name]).cast(kind) if t.get(name) else sf.lit(None).cast(kind)


def read_orders(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame:
    o = plan["orders"]
    orders = pinned(spark, catalog, o).select(
        c(o["key"]).cast("string").alias("order"),
        optional(o, "person", "string").alias("buyer"),
        c(o["ordered"]).cast("timestamp").alias("ordered"),
        optional(o, "delivered", "timestamp").alias("delivered"),
        optional(o, "estimated", "timestamp").alias("estimated"),
    )
    orders = cut_orders(orders.where(sf.col("ordered").isNotNull()).dropDuplicates(["order"]), plan)
    p = plan.get("people")
    if not p:
        return orders.withColumn("person", sf.col("buyer")).withColumn(
            "region", sf.lit(None).cast("string")
        )
    people = pinned(spark, catalog, p).select(
        c(p["key"]).cast("string").alias("buyer"),
        optional(p, "person", "string").alias("unique"),
        optional(p, "region", "string").alias("region"),
    )
    joined = orders.join(people.dropDuplicates(["buyer"]), "buyer", "left")
    return joined.withColumn("person", sf.coalesce("unique", "buyer")).drop("unique")


def cut_orders(orders: DataFrame, plan: Plan) -> DataFrame:
    cut = read_cut(plan)
    if not cut:
        return orders
    at = sf.lit(cut).cast("timestamp")
    late = sf.when(sf.col("delivered") <= at, sf.col("delivered"))
    return orders.where(sf.col("ordered") <= at).withColumn("delivered", late)


def plant_shift(base: DataFrame, plan: Plan) -> DataFrame:
    plant = (plan.get("replay") or {}).get("plant")
    if not plant:
        return base
    days = sf.expr(f"INTERVAL {int(plant['days'])} DAYS")
    shifted = sf.col("delivered") + days
    inside = shifted <= sf.lit(read_cut(plan)).cast("timestamp")
    moved = sf.when((sf.col("region") == sf.lit(str(plant["region"]))) & inside, shifted)
    return base.withColumn("delivered", sf.coalesce(moved, sf.col("delivered")))


def read_lines(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame | None:
    lines = plan.get("lines")
    if not lines:
        return None
    rows = pinned(spark, catalog, lines).select(
        c(lines["key"]).cast("string").alias("order"),
        c(lines["item"]).cast("string").alias("product"),
        optional(lines, "amount", "double").alias("amount"),
        optional(lines, "freight", "double").alias("freight"),
    )
    products = plan.get("products")
    if products:
        info = pinned(spark, catalog, products).select(
            c(products["key"]).cast("string").alias("product"),
            optional(products, "category", "string").alias("category"),
            optional(products, "photos", "double").alias("photos"),
            optional(products, "description", "double").alias("description_length"),
        )
        rows = rows.join(info.dropDuplicates(["product"]), "product", "left")
    else:
        rows = rows.select("*", *(sf.lit(None).alias(n) for n in ("category", "photos")))
        rows = rows.withColumn("description_length", sf.lit(None).cast("double"))
    return rows.groupBy("order").agg(
        sf.count(sf.lit(1)).cast("double").alias("item_count"),
        sf.sum("amount").alias("price"),
        (sf.sum("freight") / sf.sum("amount")).alias("freight_share"),
        sf.min("category").alias("category"),
        sf.avg("photos").alias("photos"),
        sf.avg("description_length").alias("description_length"),
    )


def read_reviews(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame | None:
    r = plan.get("reviews")
    if not r or not r.get("created"):
        return None
    text = optional(r, "text", "string")
    rows = pinned(spark, catalog, r).select(
        c(r["key"]).cast("string").alias("order"),
        optional(r, "score", "double").alias("score"),
        (sf.length(sf.trim(text)) > 0).cast("int").alias("written"),
        c(r["created"]).cast("timestamp").alias("created"),
    )
    first = Window.partitionBy("order").orderBy("created")
    rows = rows.where(sf.col("created").isNotNull())
    if read_cut(plan):
        rows = rows.where(sf.col("created") <= sf.lit(read_cut(plan)).cast("timestamp"))
    return rows.withColumn("n", sf.row_number().over(first)).where("n = 1").drop("n")


def add_history(orders: DataFrame, reviews: DataFrame | None) -> DataFrame:
    t = sf.col("ordered").cast("long")
    earlier = Window.partitionBy("person").orderBy(t).rangeBetween(Window.unboundedPreceding, -1)
    later = Window.partitionBy("person").orderBy(t).rangeBetween(1, Window.unboundedFollowing)
    out = (
        orders.withColumn("past_orders", sf.count(sf.lit(1)).over(earlier).cast("double"))
        .withColumn("days_since_prev", (t - sf.max(t).over(earlier)) / DAY)
        .withColumn("next_ordered", sf.min(t).over(later))
    )
    if reviews is None:
        return out.withColumn("past_reviews", sf.lit(0.0)).withColumn("past_written", sf.lit(0.0))
    by_person = reviews.join(orders.select("order", "person"), "order").select(
        sf.col("person").alias("p"), sf.col("created").alias("at"), "written"
    )
    past = (
        out.select("order", "person", "ordered")
        .join(by_person, (sf.col("p") == sf.col("person")) & (sf.col("at") < sf.col("ordered")))
        .groupBy("order")
        .agg(
            sf.count(sf.lit(1)).cast("double").alias("past_reviews"),
            sf.sum("written").cast("double").alias("past_written"),
        )
    )
    filled = out.join(past, "order", "left")
    return filled.fillna(0.0, subset=["past_reviews", "past_written"])


def build_base(spark: SparkSession, catalog: str, plan: Plan) -> tuple[DataFrame, DataFrame | None]:
    reviews = read_reviews(spark, catalog, plan)
    base = add_history(plant_shift(read_orders(spark, catalog, plan), plan), reviews)
    lines = read_lines(spark, catalog, plan)
    if lines is not None:
        base = base.join(lines, "order", "left")
    else:
        for name in ("item_count", "price", "freight_share", "photos", "description_length"):
            base = base.withColumn(name, sf.lit(None).cast("double"))
        base = base.withColumn("category", sf.lit(None).cast("string"))
    base = base.withColumn("category_code", sf.dense_rank().over(Window.orderBy("category")))
    base = base.withColumn("region_code", sf.dense_rank().over(Window.orderBy("region")))
    return base, reviews


def gate_delivery(frame: DataFrame) -> DataFrame:
    known = sf.col("delivered") <= sf.col("label_time")
    to_delivery = (sf.col("delivered").cast("long") - sf.col("ordered").cast("long")) / DAY
    late = (sf.col("delivered").cast("long") - sf.col("estimated").cast("long")) / DAY
    return frame.withColumn("days_to_delivery", sf.when(known, to_delivery)).withColumn(
        "days_late", sf.when(known, late)
    )


def score_wait() -> Column:
    waited = (sf.col("label_time").cast("long") - sf.col("ordered").cast("long")) / DAY
    return sf.coalesce(sf.col("days_to_delivery"), sf.lit(UNDELIVERED) + waited)


def label_outcome(
    base: DataFrame, reviews: DataFrame | None, outcome: str, days: int = REPURCHASE_DAYS
) -> DataFrame:
    if outcome == "repurchase":
        horizon = sf.col("ordered") + sf.expr(f"INTERVAL {int(days)} DAYS")
        last = base.agg(sf.max("ordered").alias("last")).collect()[0]["last"]
        gap = sf.col("next_ordered") - sf.col("ordered").cast("long")
        framed = base.withColumn("label_time", horizon).where(sf.col("label_time") <= sf.lit(last))
        labelled = framed.withColumn("label", (gap <= int(days) * DAY).cast("int"))
        labelled = labelled.fillna(0, subset=["label"])
        return gate_delivery(labelled).withColumn("rule", rule_column(outcome))
    if reviews is None:
        raise ValueError(f"outcome {outcome} needs a reviews table")
    joined = base.join(reviews, "order").withColumn("label_time", sf.col("created"))
    if outcome == "low-score-risk":
        labelled = joined.where(sf.col("score").isNotNull()).withColumn(
            "label", (sf.col("score") <= LOW_SCORE).cast("int")
        )
        return gate_delivery(labelled).withColumn("rule", rule_column(outcome))
    labelled = joined.withColumn("label", sf.coalesce("written", sf.lit(0)))
    return gate_delivery(labelled).withColumn("rule", rule_column(outcome))


def rule_column(outcome: str) -> Column:
    if is_goal(outcome):
        return sf.col("past_orders")
    if outcome == "low-score-risk":
        return score_wait()
    if outcome == "review-writer":
        return sf.col("past_written")
    return sf.when(sf.col("days_since_prev").isNull(), 0.0).otherwise(
        1e6 - sf.col("days_since_prev") * 1000 + sf.col("past_orders")
    )


def build_examples(
    base: DataFrame,
    reviews: DataFrame | None,
    outcome: str,
    labelled: DataFrame | None = None,
    days: int = REPURCHASE_DAYS,
) -> DataFrame:
    rows = label_outcome(base, reviews, outcome, days) if labelled is None else labelled
    order = Window.orderBy("label_time", "order")
    split = sf.when(sf.percent_rank().over(order) < TRAIN_SHARE, "train").otherwise("test")
    return rows.select(
        sf.col("order").alias("entity_key"),
        "label_time",
        sf.col("label").cast("int").alias("label"),
        sf.col("rule").cast("double").alias("rule"),
        *(sf.col(f).cast("double").alias(f) for f in FEATURES),
        split.alias("split"),
    )


def score_table(dataset: str, outcome: str) -> str:
    return f"score_{dataset}_{outcome.replace('-', '_')}"


def build_scoring(base: DataFrame, reviews: DataFrame | None) -> DataFrame:
    now = base.agg(sf.max("ordered").alias("now")).collect()[0]["now"]
    framed = gate_delivery(base.withColumn("label_time", sf.lit(now).cast("timestamp")))
    recent = sf.col("ordered") >= sf.lit(now) - sf.expr(f"INTERVAL {OPEN_DAYS} DAYS")
    if reviews is None:
        framed = framed.withColumn("reviewed", sf.lit(False))
    else:
        seen = reviews.select("order", sf.lit(True).alias("reviewed"))
        framed = framed.join(seen, "order", "left").fillna(False, subset=["reviewed"])
    return framed.select(
        sf.col("order").alias("entity_key"),
        (sf.col("delivered").isNull() & recent).alias("open"),
        sf.col("delivered").isNotNull().alias("delivered"),
        "reviewed",
        sf.col("person").cast("string").alias("person"),
        "ordered",
        sf.col("category").cast("string").alias("category"),
        sf.col("region").cast("string").alias("region"),
        *(rule_column(o).cast("double").alias(rule_name(o)) for o in (*OUTCOMES, "goal-")),
        *(sf.col(f).cast("double").alias(f) for f in FEATURES),
    )


def rule_name(outcome: str) -> str:
    if is_goal(outcome):
        return "rule_goal"
    return "rule_" + outcome.replace("-", "_")


def label_goal_examples(
    spark: SparkSession, catalog: str, base: DataFrame, outcome: dict[str, Any]
) -> DataFrame:
    rows = label_goal(spark, catalog, NAMESPACE, base, outcome["custom"])
    return gate_delivery(rows).withColumn("rule", rule_column(outcome["name"]))


def read_order_products(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame | None:
    lines = plan.get("lines")
    if not lines:
        return None
    return pinned(spark, catalog, lines).select(
        c(lines["key"]).cast("string").alias("entity_key"),
        c(lines["item"]).cast("string").alias("product"),
    )
