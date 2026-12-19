"""The profiles job: one row per entity and measure into `ds_<id>__profiles`.

The table goes to the personal catalog when the machine says the key is personal; it is never
written to the cube, so Ask CEAP and the analyst cannot read it.
"""

import argparse
import json

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.find.common import (
    NAMESPACE,
    VERSION,
    Run,
    StateTable,
    open_session,
    parse_run,
    read_grain,
    record_run,
    write_profiles,
)
from ceap_jobs.profiles.build import (
    card_profiles,
    customer_profiles,
    template_profiles,
    zone_profiles,
)
from ceap_jobs.profiles.plan import ProfilePlan, read_profile_plan

FINDER = "profiles"


def source(spark: SparkSession, run: Run, dataset: str) -> DataFrame:
    return spark.table(f"{run.catalog}.{NAMESPACE}.ds_{dataset}")


def latest(spark: SparkSession, run: Run, dataset: str) -> DataFrame:
    df = source(spark, run, dataset)
    top = df.agg(sf.max(VERSION).alias("v")).first()
    return df.where(sf.col(VERSION) == (top["v"] if top else -1))


def build_profiles(spark: SparkSession, run: Run, plan: ProfilePlan) -> DataFrame:
    if plan.kind == "zone":
        body = zone_profiles(read_grain(spark, run, "base"), plan)
    elif plan.kind == "template":
        body = template_profiles(read_grain(spark, run, "base"))
    else:
        table = source(spark, run, run.dataset).where(sf.col(VERSION) == run.version)
        if plan.kind == "card":
            body = card_profiles(table, plan)
        else:
            body = customer_profiles(table, plan, lambda d: latest(spark, run, d))
    return body.withColumn("entity_kind", sf.lit(plan.noun or plan.kind))


def run(argv: list[str], db: StateTable, spark: SparkSession | None = None) -> int:
    the_run, args = parse_run(argv, FINDER)
    parser = argparse.ArgumentParser(prog="ceap-profiles")
    parser.add_argument("--plan", type=lambda v: read_profile_plan(json.loads(v)), required=True)
    plan: ProfilePlan = parser.parse_known_args(argv)[0].plan
    spark = spark or open_session(the_run, args)
    body = build_profiles(spark, the_run, plan).cache()
    if body.limit(1).count() == 0:
        record_run(db, the_run, None, 0, skip=f"No profiles: no {plan.kind} has a row.")
        return 0
    rows = write_profiles(spark, body, the_run)
    record_run(db, the_run, None, rows)
    return rows
