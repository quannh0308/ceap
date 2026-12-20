import math
import statistics
from dataclasses import dataclass, field

from pyspark.sql import Column, DataFrame
from pyspark.sql import functions as sf

NUMERIC_TYPES = ("tinyint", "smallint", "int", "bigint", "float", "double", "decimal")
STRING_TYPES = ("string", "varchar", "char")
AMOUNT_WORDS = (
    "quantity",
    "qty",
    "count",
    "amount",
    "price",
    "cost",
    "total",
    "fare",
    "fee",
    "units",
    "sales",
)
CODE_MIN_DISTINCT = 100
CODE_MAX_LENGTH = 12
NATURAL_WORDS = ("city", "state", "name", "street", "address", "country", "region", "town")
SHAPE_MIN_SHARE = 0.05
UNIQUE_SHARE = 0.99
MAD_LIMIT = 3.0
MAD_SCALE = 1.4826
DUP_FLAG = "_ceap_dup"
REVERSAL_CODES = ("3", "4")


@dataclass(frozen=True)
class Roles:
    entity_key: list[str] = field(default_factory=list)
    time_column: str | None = None
    personal: list[str] = field(default_factory=list)


@dataclass(frozen=True)
class ColumnFacts:
    name: str
    data_type: str
    distinct: int = 0
    mean_length: float = 0.0
    rows_per_day: list[tuple[str, int]] = field(default_factory=list)


@dataclass(frozen=True)
class Check:
    check_id: str
    kind: str
    column: str
    condition: Column | None = None
    source: str = "built_in"
    names: tuple[str, ...] = ()
    reversal: Column | None = None


def quote(name: str) -> Column:
    return sf.col(f"`{name}`")


def find_shape(col: Column) -> Column:
    digits = sf.regexp_replace(col.cast("string"), "[0-9]", "9")
    return sf.regexp_replace(digits, "[A-Za-z]+", "A")


def is_amount(facts: ColumnFacts) -> bool:
    name = facts.name.lower()
    return facts.data_type.startswith(NUMERIC_TYPES) and any(w in name for w in AMOUNT_WORDS)


def is_natural_words(name: str) -> bool:
    return any(w in name.lower() for w in NATURAL_WORDS)


def is_code(facts: ColumnFacts, roles: Roles) -> bool:
    if not facts.data_type.startswith(STRING_TYPES) or facts.name in roles.personal:
        return False
    if is_natural_words(facts.name):
        return False
    return facts.distinct >= CODE_MIN_DISTINCT and 0 < facts.mean_length <= CODE_MAX_LENGTH


def is_unique_key(facts: dict[str, ColumnFacts], roles: Roles, rows: int) -> bool:
    if len(roles.entity_key) != 1 or roles.entity_key[0] not in facts or rows == 0:
        return False
    return facts[roles.entity_key[0]].distinct >= UNIQUE_SHARE * rows


def build_not_empty(facts: ColumnFacts) -> Check:
    col = quote(facts.name)
    empty = col.isNull()
    if facts.data_type.startswith(STRING_TYPES):
        empty = empty | (sf.trim(col) == "")
    return Check(f"not_empty:{facts.name}", "not_empty", facts.name, empty)


def find_reversal_code(facts: list[ColumnFacts]) -> Column | None:
    for f in facts:
        if f.name.lower() == "payment_type" and f.data_type.startswith(NUMERIC_TYPES):
            return quote(f.name).cast("string").isin(*REVERSAL_CODES)
    return None


def build_non_negative(facts: ColumnFacts, code: Column | None = None) -> Check:
    condition = quote(facts.name) < 0
    reversal = None if code is None else condition & code
    return Check(
        f"non_negative:{facts.name}", "non_negative", facts.name, condition, reversal=reversal
    )


def build_pattern(name: str, shapes: list[str]) -> Check:
    col = quote(name)
    off = col.isNotNull() & (sf.trim(col) != "") & ~find_shape(col).isin(shapes)
    return Check(f"pattern:{name}", "pattern", name, off)


def find_outlier_days(days: list[tuple[str, int]]) -> list[str]:
    if len(days) < 3:
        return []
    logs = [math.log(max(c, 1)) for _, c in days]
    median = statistics.median(logs)
    mad = max(MAD_SCALE * statistics.median(abs(v - median) for v in logs), 0.01)
    return [d for (d, _), v in zip(days, logs, strict=True) if abs(v - median) > MAD_LIMIT * mad]


def build_volume(name: str, days: list[tuple[str, int]]) -> Check | None:
    outliers = find_outlier_days(days)
    if not days:
        return None
    condition = sf.to_date(quote(name)).cast("string").isin(outliers) if outliers else sf.lit(False)
    return Check(f"volume:{name}", "volume", name, condition)


def plan_checks(
    facts: list[ColumnFacts], roles: Roles, rows: int, shapes: dict[str, list[str]]
) -> list[Check]:
    by_name = {f.name: f for f in facts}
    checks = [build_not_empty(f) for f in facts]
    code = find_reversal_code(facts)
    checks += [build_non_negative(f, code) for f in facts if is_amount(f)]
    checks += [build_pattern(name, found) for name, found in shapes.items() if found]
    if is_unique_key(by_name, roles, rows):
        key = roles.entity_key[0]
        checks.append(Check(f"unique_key:{key}", "unique_key", key, sf.col(DUP_FLAG)))
    time = by_name.get(roles.time_column or "")
    if time:
        volume = build_volume(time.name, time.rows_per_day)
        checks += [volume] if volume else []
        checks.append(Check(f"fresh:{time.name}", "fresh", time.name))
    return checks


def find_code_columns(facts: list[ColumnFacts], roles: Roles) -> list[str]:
    return [f.name for f in facts if is_code(f, roles) and f.name != roles.time_column]


def find_dominant_shapes(df: DataFrame, names: list[str]) -> dict[str, list[str]]:
    if not names:
        return {}
    cells = [
        sf.struct(sf.lit(name).alias("c"), find_shape(quote(name)).alias("shape")) for name in names
    ]
    stacked = df.select(sf.explode(sf.array(*cells)).alias("cell")).select("cell.*")
    counts = stacked.where(sf.col("shape").isNotNull() & (sf.trim("shape") != ""))
    rows = counts.groupBy("c", "shape").count().collect()
    totals: dict[str, int] = {}
    for r in rows:
        totals[r["c"]] = totals.get(r["c"], 0) + int(r["count"])
    shapes: dict[str, list[str]] = {name: [] for name in names}
    for r in rows:
        if int(r["count"]) >= SHAPE_MIN_SHARE * totals[r["c"]]:
            shapes[r["c"]].append(str(r["shape"]))
    return {name: sorted(found) for name, found in shapes.items()}


def flag_duplicates(df: DataFrame, roles: Roles, checks: list[Check]) -> DataFrame:
    if not any(c.kind == "unique_key" for c in checks):
        return df
    key = roles.entity_key[0]
    dups = df.groupBy(quote(key).alias("_k")).count().where(sf.col("count") > 1).select("_k")
    flagged = df.join(dups.withColumn(DUP_FLAG, sf.lit(True)), quote(key) == sf.col("_k"), "left")
    return flagged.drop("_k").withColumn(DUP_FLAG, sf.coalesce(sf.col(DUP_FLAG), sf.lit(False)))
