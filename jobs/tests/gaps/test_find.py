import csv
import json
from datetime import date, datetime, timedelta

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.gaps.job import (
    GapError,
    build_gap_id,
    compute_gap_id,
    find_gaps,
    render_gap_sql,
    snapshot_dataset,
)
from tests.gaps.conftest import (
    FIXTURES,
    INGEST_DAY,
    SECOND_INGEST_DAY,
    SECOND_VERSION_ROWS,
    load_template,
)

KNOWN = json.loads((FIXTURES / "known_gaps.json").read_text(encoding="utf-8"))


def test_render_gap_sql_replaces_both_placeholders() -> None:
    sql = (
        "SELECT * FROM {{dataset}} WHERE d < date '{{run_day}}' "
        "AND x IN (SELECT y FROM {{dataset}})"
    )
    got = render_gap_sql(sql, "snapshot_orders", date(2026, 12, 9))
    assert got == (
        "SELECT * FROM snapshot_orders WHERE d < date '2026-12-09' "
        "AND x IN (SELECT y FROM snapshot_orders)"
    )


def test_compute_gap_id_matches_the_spark_column(spark: SparkSession) -> None:
    df = spark.createDataFrame([("85123A", "description"), ("ü b", "x")], ["subject", "field"])
    got = [row[0] for row in df.select(build_gap_id("catalog-fill")).collect()]
    assert got == [
        compute_gap_id("catalog-fill", "85123A", "description"),
        compute_gap_id("catalog-fill", "ü b", "x"),
    ]
    assert all(len(gap_id) == 16 for gap_id in got)


def test_compute_gap_id_depends_on_every_part() -> None:
    ids = {
        compute_gap_id("p", "s", "f"),
        compute_gap_id("q", "s", "f"),
        compute_gap_id("p", "t", "f"),
        compute_gap_id("p", "s", "g"),
        compute_gap_id("p", "s\nf", ""),
    }
    assert len(ids) == 5


@pytest.mark.parametrize(
    ("version", "run_day", "rows"),
    [
        (1, INGEST_DAY - timedelta(days=1), 0),
        (1, INGEST_DAY, 3000),
        (2, SECOND_INGEST_DAY - timedelta(days=1), 0),
        (2, SECOND_INGEST_DAY, SECOND_VERSION_ROWS),
    ],
)
def test_snapshot_reads_one_version_up_to_the_run_day(
    spark: SparkSession, datasets: dict[str, str], version: int, run_day: date, rows: int
) -> None:
    view = snapshot_dataset(spark, datasets["online_retail"], version, run_day)
    assert view == "snapshot_ds_online_retail"
    assert spark.table(view).count() == rows


def test_find_gaps_keeps_the_smallest_detail_per_gap(spark: SparkSession) -> None:
    sql = (
        "SELECT * FROM VALUES ('a', 'f', 'zeta', true), ('a', 'f', 'alpha', false), "
        "('b', 'f', NULL, NULL), (NULL, 'f', 'x', true) AS t(subject, field, detail, flag)"
    )
    rows = {r["subject"]: r.asDict() for r in find_gaps(spark, sql, "p", ["flag"]).collect()}
    assert rows == {
        "a": {"gap_id": compute_gap_id("p", "a", "f"), "detail": "alpha", "subject": "a"}
        | {"field": "f", "flag": False},
        "b": {"gap_id": compute_gap_id("p", "b", "f"), "detail": None, "subject": "b"}
        | {"field": "f", "flag": False},
    }


def test_find_gaps_casts_subjects_and_allows_no_detail(spark: SparkSession) -> None:
    sql = "SELECT * FROM VALUES (12, 'f') AS t(subject, field)"
    [row] = find_gaps(spark, sql, "p", []).collect()
    assert (row["subject"], row["detail"]) == ("12", None)


@pytest.mark.parametrize(
    ("sql", "exclude", "code", "message"),
    [
        ("SELECT 'f' AS field", [], "bad_gap_output", "no subject column"),
        ("SELECT 'a' AS subject", [], "bad_gap_output", "no field column"),
        ("SELECT 'a' AS subject, 'f' AS field, 1 AS flag", ["flag"], "bad_gap_output", "flag"),
        ("SELECT 'a' AS subject, 'f' AS field", ["flag"], "bad_gap_output", "flag"),
        ("SELECT FROM WHERE", [], "gap_sql_error", "PARSE_SYNTAX_ERROR"),
        ("SELECT * FROM no_such_table", [], "gap_sql_error", "no_such_table"),
    ],
)
def test_find_gaps_rejects_bad_output(
    spark: SparkSession, sql: str, exclude: list[str], code: str, message: str
) -> None:
    with pytest.raises(GapError, match=message) as caught:
        find_gaps(spark, sql, "p", exclude)
    assert caught.value.code == code
    assert str(caught.value).startswith(code + ": ")


def run_template(
    spark: SparkSession, datasets: dict[str, str], name: str, run_day: date
) -> dict[str, int]:
    t = load_template(name)
    view = snapshot_dataset(spark, datasets[t.dataset], 1, run_day)
    gaps = find_gaps(spark, render_gap_sql(t.sql, view, run_day), t.program, t.exclude)
    counts = {"gaps": gaps.count(), "subjects": gaps.select("subject").distinct().count()}
    for flag in t.exclude:
        counts[flag] = gaps.where(gaps[flag]).count()
    return counts


@pytest.mark.parametrize(
    ("run_day", "discontinued"),
    [(date(2011, 3, 1), 0), (date(2026, 12, 9), KNOWN["catalog-fill"])],
)
def test_catalog_fill_template_runs_on_spark(
    spark: SparkSession, datasets: dict[str, str], run_day: date, discontinued: int
) -> None:
    got = run_template(spark, datasets, "catalog-fill", run_day)
    want = KNOWN["catalog-fill"]
    assert got == {"gaps": want, "subjects": want, "discontinued": discontinued}


def count_review_flags(run_day: date) -> tuple[int, int]:
    with (FIXTURES / "olist_orders.csv").open(encoding="utf-8", newline="") as handle:
        rows = [r for r in csv.DictReader(handle) if not r["review_score"]]
    edge = datetime.combine(run_day - timedelta(days=7), datetime.min.time())
    recent = sum(
        1
        for r in rows
        if not r["order_delivered_customer_date"]
        or datetime.fromisoformat(r["order_delivered_customer_date"]) > edge
    )
    return sum(1 for r in rows if r["order_status"] != "delivered"), recent


@pytest.mark.parametrize("run_day", [date(2017, 6, 1), date(2019, 1, 1)])
def test_review_request_template_runs_on_spark(
    spark: SparkSession, datasets: dict[str, str], run_day: date
) -> None:
    not_delivered, too_recent = count_review_flags(run_day)
    got = run_template(spark, datasets, "review-request", run_day)
    want = KNOWN["review-request"]
    assert got == {
        "gaps": want,
        "subjects": want,
        "not_delivered": not_delivered,
        "too_recent": too_recent,
    }
