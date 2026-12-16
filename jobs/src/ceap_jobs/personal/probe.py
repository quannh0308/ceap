import argparse
import json
import time
import uuid
from collections.abc import Callable
from datetime import UTC, datetime
from typing import Any

from pyspark.sql import SparkSession

from ceap_jobs.names import check_dataset_id
from ceap_jobs.personal.run import (
    RunSecrets,
    Sts,
    build_personal_catalog_conf,
    delete_run_secret,
    read_run_credentials,
    sweep_run_secrets,
    write_run_secret,
)
from ceap_jobs.session import Catalog, build_session

RUN_CATALOG = "personalrun"
ROLE_CATALOG = "personalrole"
NAMESPACE = "ceap"
MATCH_SAMPLE_TABLE = "ds_olist_customers"


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    for name in (
        "read_role_arn",
        "run_secret_prefix",
        "personal_bucket_arn",
        "personal_catalog_id",
        "region",
        "catalog",
        "catalog_id",
        "warehouse",
    ):
        parser.add_argument(f"--{name}", required=True)
    parser.add_argument("--dataset", required=True)
    parser.add_argument("--other_dataset", required=True)
    args, _ = parser.parse_known_args(argv)
    return args


def try_count(spark: SparkSession, table: str) -> dict[str, Any]:
    started = time.monotonic()
    try:
        rows = int(spark.sql(f"SELECT count(*) AS n FROM {table}").first()["n"])  # type: ignore[index]
        return {
            "table": table,
            "outcome": "allowed",
            "rows": rows,
            "seconds": round(time.monotonic() - started, 1),
        }
    except Exception as err:  # noqa: BLE001 - the probe records every refusal kind
        return {
            "table": table,
            "outcome": "denied",
            "error": f"{type(err).__name__}: {str(err)[:300]}",
        }


def time_match(spark: SparkSession, lake: str) -> dict[str, Any]:
    started = time.monotonic()
    pairs = spark.sql(
        f"SELECT count(*) AS n FROM {lake}.{NAMESPACE}.{MATCH_SAMPLE_TABLE} a "
        f"JOIN {lake}.{NAMESPACE}.{MATCH_SAMPLE_TABLE} b "
        "ON a.customer_zip_code_prefix = b.customer_zip_code_prefix "
        "AND a.customer_id < b.customer_id "
        "WHERE levenshtein(a.customer_city, b.customer_city) <= 2"
    ).first()
    return {
        "pairs": int(pairs["n"]) if pairs else 0,
        "seconds": round(time.monotonic() - started, 1),
    }


def run(
    argv: list[str], sts: Sts, secrets: RunSecrets, emit: Callable[[str], None] = print
) -> dict[str, Any]:
    args = parse_args(argv)
    for dataset in (args.dataset, args.other_dataset):
        check_dataset_id(dataset)
    swept = sweep_run_secrets(secrets, args.run_secret_prefix, datetime.now(UTC))
    run_secret = f"{args.run_secret_prefix}{uuid.uuid4().hex}"
    write_run_secret(sts, secrets, args.read_role_arn, run_secret, args.dataset)
    try:
        creds = read_run_credentials(secrets, run_secret)
        spark = build_session(
            "ceap-personal-probe",
            Catalog(args.catalog, args.catalog_id, args.warehouse),
            Catalog(ROLE_CATALOG, args.personal_catalog_id, args.warehouse),
        )
        for key, value in build_personal_catalog_conf(
            RUN_CATALOG, args.region, args.personal_bucket_arn, creds
        ).items():
            spark.conf.set(key, value)
        result = {
            "dataset": creds.dataset,
            "swept_secrets": len(swept),
            "lake_with_job_role": try_count(
                spark, f"{args.catalog}.{NAMESPACE}.{MATCH_SAMPLE_TABLE}"
            ),
            "own_table_with_run_credentials": try_count(
                spark, f"{RUN_CATALOG}.{NAMESPACE}.ds_{creds.dataset}"
            ),
            "other_table_with_run_credentials": try_count(
                spark, f"{RUN_CATALOG}.{NAMESPACE}.ds_{args.other_dataset}"
            ),
            "own_table_with_job_role": try_count(
                spark, f"{ROLE_CATALOG}.{NAMESPACE}.ds_{creds.dataset}"
            ),
            "match_sample": time_match(spark, args.catalog),
        }
    finally:
        delete_run_secret(secrets, run_secret)
    emit("personal_probe " + json.dumps(result))
    return result
