from dataclasses import dataclass

from pyspark.sql import Column, DataFrame
from pyspark.sql import functions as sf

from ceap_jobs.checks.plan import ColumnFacts, Roles, is_amount, quote

TIERS = ("top", "at_risk", "dormant", "new", "growing")
SPEND_WORDS = ("amount", "total", "sales", "spend", "price", "fare", "value")
PERSON_WORDS = ("customer", "account", "client", "user", "member", "name", "buyer")
TOP_SHARE = 0.95
RECENT_SHARE = 0.75
AT_RISK_DROP = 0.5


@dataclass(frozen=True)
class Tiers:
    amount: str
    customers: int
    counts: dict[str, int]


def pick_amount(facts: list[ColumnFacts]) -> str | None:
    amounts = [f.name for f in facts if is_amount(f)]
    for word in SPEND_WORDS:
        for name in amounts:
            if word in name.lower():
                return name
    return None


def is_person_key(roles: Roles) -> bool:
    if len(roles.entity_key) != 1:
        return False
    key = roles.entity_key[0]
    return key in roles.personal or any(w in key.lower() for w in PERSON_WORDS)


def to_number(col: Column, data_type: str) -> Column:
    if data_type.startswith(("timestamp", "date")):
        return sf.unix_timestamp(col.cast("timestamp")).cast("double")
    return col.cast("double")


def summarize_customers(df: DataFrame, key: str, amount: str, when: Column) -> DataFrame:
    bounds = df.agg(sf.min(when).alias("lo"), sf.max(when).alias("hi")).first()
    lo = float(bounds["lo"] or 0.0) if bounds else 0.0
    hi = float(bounds["hi"] or 0.0) if bounds else 0.0
    middle, recent = lo + (hi - lo) / 2, lo + (hi - lo) * RECENT_SHARE
    spend = sf.abs(quote(amount).cast("double"))
    return df.groupBy(quote(key).alias("k")).agg(
        sf.sum(spend).alias("spend"),
        sf.sum(sf.when(when > middle, spend).otherwise(0.0)).alias("late"),
        sf.sum(sf.when(when <= middle, spend).otherwise(0.0)).alias("early"),
        (sf.max(when) <= recent).alias("quiet"),
        (sf.min(when) > recent).alias("fresh"),
    )


def label_tiers(customers: DataFrame) -> DataFrame:
    found = customers.approxQuantile("spend", [TOP_SHARE], 0.001)
    cut = found[0] if found else 0.0
    dropped = (sf.col("early") > 0) & (sf.col("late") < AT_RISK_DROP * sf.col("early"))
    tier = (
        sf.when(sf.col("spend") > sf.lit(cut), "top")
        .when(sf.col("quiet"), "dormant")
        .when(dropped, "at_risk")
        .when(sf.col("fresh"), "new")
        .otherwise("growing")
    )
    return customers.withColumn("tier", tier)


def find_value_tiers(df: DataFrame, facts: list[ColumnFacts], roles: Roles) -> Tiers | None:
    amount = pick_amount(facts)
    times = {f.name: f.data_type for f in facts}
    if amount is None or roles.time_column not in times or not is_person_key(roles):
        return None
    when = to_number(quote(roles.time_column or ""), times[roles.time_column or ""])
    customers = summarize_customers(df, roles.entity_key[0], amount, when)
    rows = label_tiers(customers).groupBy("tier").count().collect()
    counts = {t: 0 for t in TIERS}
    counts.update({str(r["tier"]): int(r["count"]) for r in rows})
    return Tiers(amount, sum(counts.values()), counts)
