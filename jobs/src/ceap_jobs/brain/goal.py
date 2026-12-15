import re
from typing import Any

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.names import check_dataset_id

GOAL_PREFIX = "goal-"
MAX_CONDITION = 500
MAX_HORIZON = 365
GOAL_RULE = "the buyer's earlier orders, most first"
TOKEN = re.compile(
    r"""\s*('(?:[^']|'')*'|"[^"]+"|[A-Za-z_][A-Za-z0-9_]*|[0-9]+(?:\.[0-9]+)?|<>|!=|<=|>=|\|\||[=<>+\-*/%(),])"""
)
KEYWORDS = frozenset(
    [
        "and",
        "or",
        "not",
        "is",
        "null",
        "like",
        "in",
        "between",
        "true",
        "false",
        "case",
        "when",
        "then",
        "else",
        "end",
        "as",
        "varchar",
        "bigint",
        "double",
        "date",
        "timestamp",
    ]
)
FUNCTIONS = frozenset(
    [
        "regexp_like",
        "length",
        "lower",
        "upper",
        "trim",
        "coalesce",
        "abs",
        "substr",
        "cast",
        "round",
    ]
)
COLUMN = re.compile(r"^[A-Za-z_][A-Za-z0-9_ ]{0,127}$")


def is_goal(name: str) -> bool:
    return name.startswith(GOAL_PREFIX)


def split_tokens(condition: str) -> list[str]:
    tokens, rest = [], condition
    while rest.strip():
        m = TOKEN.match(rest)
        if not m:
            raise ValueError(f"cannot read the goal condition near {rest.strip()[:10]!r}")
        tokens.append(m.group(1))
        rest = rest[m.end() :]
    return tokens


def check_token(token: str, following: str) -> None:
    lower = token.lower()
    if following == "(" and token[0].isalpha() and lower not in FUNCTIONS | KEYWORDS:
        raise ValueError(f"function {token} is not on the allow list")
    if token.startswith('"') and not COLUMN.match(token.strip('"')):
        raise ValueError(f"{token} is not a column name")


def to_spark(condition: str) -> str:
    if not condition or len(condition) > MAX_CONDITION:
        raise ValueError(f"a goal condition is 1-{MAX_CONDITION} characters")
    tokens = split_tokens(condition)
    for i, t in enumerate(tokens):
        check_token(t, tokens[i + 1] if i + 1 < len(tokens) else "")
    if tokens.count("(") != tokens.count(")"):
        raise ValueError("the goal condition has unbalanced parentheses")
    return " ".join(f"`{t.strip(chr(34))}`" if t.startswith('"') else t for t in tokens)


def check_goal(outcome: dict[str, Any]) -> dict[str, Any]:
    spec = outcome.get("custom")
    if not spec:
        raise ValueError(f"goal {outcome['name']!r} has no label")
    check_dataset_id(spec["table"])
    int(spec["version"])
    for k in ("key", "time"):
        if spec.get(k) and not COLUMN.match(str(spec[k])):
            raise ValueError(f"{k} {spec[k]!r} of goal {outcome['name']!r} is not a column name")
    if not spec.get("key"):
        raise ValueError(f"goal {outcome['name']!r} has no order key")
    horizon = int(spec.get("horizonDays") or 0)
    if not 0 < horizon <= MAX_HORIZON:
        raise ValueError(f"goal {outcome['name']!r} needs a horizon of 1-{MAX_HORIZON} days")
    to_spark(spec["condition"])
    return outcome


def define_goal(outcome: dict[str, Any]) -> dict[str, Any]:
    spec = outcome["custom"]
    return {
        "definition": f"a row of {spec['table']} matches {spec['condition']} "
        f"within {int(spec['horizonDays'])} days of the order",
        "thresholds": {},
        "horizonDays": int(spec["horizonDays"]),
        "bias": f"orders from the last {int(spec['horizonDays'])} days have no label yet "
        "and are left out",
    }


def label_goal(
    spark: SparkSession, catalog: str, namespace: str, base: DataFrame, spec: dict[str, Any]
) -> DataFrame:
    table = f"{catalog}.{namespace}.ds_{spec['table']}"
    rows = spark.table(table).where(sf.col("_dataset_version") == sf.lit(int(spec["version"])))
    matched = rows.where(sf.expr(to_spark(spec["condition"])))
    at = sf.col(f"`{spec['time']}`").cast("timestamp") if spec.get("time") else sf.lit(None)
    hits = matched.groupBy(sf.col(f"`{spec['key']}`").cast("string").alias("order")).agg(
        sf.min(at.cast("timestamp")).alias("hit_at"), sf.lit(1).alias("hit")
    )
    horizon = sf.col("ordered") + sf.expr(f"INTERVAL {int(spec['horizonDays'])} DAYS")
    last = base.agg(sf.max("ordered").alias("last")).collect()[0]["last"]
    framed = base.withColumn("label_time", horizon).where(sf.col("label_time") <= sf.lit(last))
    joined = framed.join(hits, "order", "left")
    within = sf.col("hit_at").isNull() | (sf.col("hit_at") <= sf.col("label_time"))
    label = sf.when(sf.col("hit").isNotNull() & within, 1).otherwise(0)
    return joined.withColumn("label", label).drop("hit", "hit_at")
