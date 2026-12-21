import json
from datetime import datetime, timedelta
from typing import Any

import pytest
from pyspark.sql import SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.cube.digest import GRID, from_quantiles, merge, quantile
from ceap_jobs.cube.job import CountsDoNotMatchError, run, same_copy
from ceap_jobs.cube.plan import read_plan


class FakeDb:
    def __init__(self) -> None:
        self.items: dict[tuple[str, str], dict[str, Any]] = {}

    def put_item(self, **kwargs: Any) -> None:
        item = kwargs["Item"]
        self.items[(item["pk"]["S"], item["sk"]["S"])] = item

    def body(self, pk: str) -> dict[str, Any]:
        result: dict[str, Any] = json.loads(self.items[(pk, "VERSION#000001")]["body"]["S"])
        return result


TAXI_RULES = [
    {
        "name": "negative trip distance",
        "kind": "error",
        "column": "trip_distance",
        "op": "<",
        "value": 0,
    },
    {
        "name": "negative fare with no reversal code",
        "kind": "error",
        "column": "fare_amount",
        "op": "<",
        "value": 0,
        "unless": "payment_type",
        "unlessValues": ["3", "4"],
    },
    {
        "name": "reversal",
        "kind": "reversal",
        "column": "fare_amount",
        "op": "<",
        "value": 0,
        "unless": "payment_type",
        "unlessValues": ["3", "4"],
    },
    {"name": "ride under 1 minute", "kind": "drop", "column": "_duration", "op": "<", "value": 60},
    {"name": "speed over 80 mph", "kind": "drop", "column": "_speed", "op": ">", "value": 80},
]


def taxi_plan(rows: int) -> dict[str, Any]:
    return {
        "dataset": "taxi_cube",
        "version": 1,
        "rows": rows,
        "shape": "trip",
        "time": "pickup",
        "end": "dropoff",
        "place": "zone",
        "amount": "fare_amount",
        "distance": "trip_distance",
        "card": "payment_type",
        "cardValue": "1",
        "cashValue": "2",
        "measures": ["trip_distance", "fare_amount", "_duration", "_fpm"],
        "empty": ["flag", "surcharge"],
        "positive": ["surcharge"],
        "byValue": ["vendor"],
        "rules": TAXI_RULES,
    }


@pytest.fixture(scope="module")
def taxi(spark: SparkSession) -> int:
    start = datetime(2014, 6, 2, 8, 0)
    rows = []
    for i in range(400):
        t = start + timedelta(days=(i % 120), hours=i % 3)
        vendor = 1 + i % 2
        flag = None if vendor == 2 and t < datetime(2014, 8, 1) else "N"
        surcharge = None if datetime(2014, 8, 1) <= t < datetime(2014, 9, 1) else 0.0
        fare, pay = 10.0 + i % 7, 1 + i % 2
        if i % 50 == 0:
            fare, pay = -5.0, 3
        dist = -1.0 if i == 7 else 2.0
        dur = 30 if i % 100 == 1 else 600
        rows.append(
            (
                t,
                t + timedelta(seconds=dur),
                dist,
                fare,
                pay,
                vendor,
                flag,
                surcharge,
                str(100 + i % 3),
            )
        )
    cols = [
        "pickup",
        "dropoff",
        "trip_distance",
        "fare_amount",
        "payment_type",
        "vendor",
        "flag",
        "surcharge",
        "zone",
    ]
    df = spark.createDataFrame(rows, cols).withColumn("_dataset_version", sf.lit(1))
    df.writeTo("local.ceap.ds_taxi_cube").using("iceberg").createOrReplace()
    return len(rows)


def test_a_trip_cube_counts_every_row_once_and_names_each_rule(
    spark: SparkSession, taxi: int
) -> None:
    db = FakeDb()
    body = run(
        ["--plan", json.dumps(taxi_plan(taxi)), "--state_table", "t", "--catalog", "local"],
        db,
        spark,
    )
    assert body["rows"] == taxi == 400
    assert body["rules"] == {
        "negative trip distance": 1,
        "negative fare with no reversal code": 0,
        "reversal": 8,
        "ride under 1 minute": 4,
        "speed over 80 mph": 4,
    }
    assert body["cleanRows"] == 400 - 1 - 8 - 4
    assert db.items[("CUBE#taxi_cube", "VERSION#000001")]["status"]["S"] == "built"
    cube = spark.table("local.ceap.ds_taxi_cube__cube")
    base = cube.where("grain = 'base'").agg(sf.sum("rows")).first()
    assert base is not None and base[0] == 400
    months = cube.where("grain = 'month'").orderBy("month").collect()
    assert [m["month"] for m in months] == ["2014-06", "2014-07", "2014-08", "2014-09"]
    assert sum(m["rows"] for m in months) == 400
    assert all(m["card"] + m["cash"] + m["rules"]["reversal"] == m["rows"] for m in months)
    assert sum(m["impossible"] for m in months) == 1 + 8
    aug = next(m for m in months if m["month"] == "2014-08")
    assert aug["empties"]["surcharge"] == aug["rows"]
    assert all(m["above_zero"]["surcharge"] == 0 for m in months)
    centroids = [(x["m"], x["w"]) for x in aug["digests"]["_duration"]]
    assert quantile(centroids, 0.5) == pytest.approx(600)
    fares = [10.0 + i % 7 for i in range(400) if i % 50 and i % 100 != 1 and i != 7]
    every = [(x["m"], x["w"]) for m in months for x in m["digests"]["fare_amount"]]
    assert sorted(fares)[len(fares) // 2] == pytest.approx(13.0)
    assert all(len(m["digests"]["fare_amount"]) == 9 for m in months) and every
    unread = cube.where("grain IN ('base', 'hour_day', 'place_band')").collect()
    assert unread and all(r["digests"]["fare_amount"] == [] for r in unread)
    by = cube.where(
        "grain = 'by_value' AND kind = 'vendor' AND band = '2' AND month = '2014-06'"
    ).first()
    assert by is not None and by["empties"]["flag"] == by["rows"]
    days = cube.where("grain = 'place_band'").select("extra").distinct().collect()
    assert {r[0] for r in days} == {"day"}
    dates = cube.where("grain = 'day'").collect()
    assert sum(d["rows"] for d in dates) == 400
    assert len({d["day"] for d in dates}) == len(dates)
    assert all(d["day"][:7] in {"2014-06", "2014-07", "2014-08", "2014-09"} for d in dates)
    assert all(
        d["day_type"] in {"weekday", "weekend"} and d["digests"]["fare_amount"] == [] for d in dates
    )
    places = cube.where("grain = 'place_day'").collect()
    assert sum(d["rows"] for d in places) == 400
    assert len({(d["day"], d["place"], d["extra"]) for d in places}) == len(places)
    assert {d["day"] for d in places} == {d["day"] for d in dates}


def test_place_hour_day_keeps_rows_and_distance_and_duration_and_sums_to_place_day(
    spark: SparkSession, taxi: int
) -> None:
    run(
        ["--plan", json.dumps(taxi_plan(taxi)), "--state_table", "t", "--catalog", "local"],
        FakeDb(),
        spark,
    )
    cube = spark.table("local.ceap.ds_taxi_cube__cube")
    hours = cube.where("grain = 'place_hour_day'").collect()
    assert sum(h["rows"] for h in hours) == 400
    assert len({(h["day"], h["place"], h["hour"]) for h in hours}) == len(hours)
    assert {h["hour"] for h in hours} == {8, 9, 10}
    assert all(h["place"] in {"100", "101", "102"} for h in hours)
    assert all(set(h["sums"]) == {"trip_distance", "_duration"} for h in hours)
    assert all(h["card"] is None and h["impossible"] is None for h in hours)
    assert all(h["digests"] == {} and h["counts"] == {} and h["rules"] == {} for h in hours)
    days: dict[tuple[str, str, str], list[float]] = {}
    for h in hours:
        one = days.setdefault((h["day"], h["place"], h["extra"]), [0, 0, 0.0, 0.0])
        one[0] += h["rows"]
        one[1] += h["clean_rows"]
        one[2] += h["sums"]["trip_distance"]
        one[3] += h["sums"]["_duration"]
    places = cube.where("grain = 'place_day'").collect()
    assert len(places) == len(days)
    for p in places:
        rows, clean, dist, dur = days[(p["day"], p["place"], p["extra"])]
        assert (p["rows"], p["clean_rows"]) == (rows, clean)
        assert p["sums"]["trip_distance"] == pytest.approx(dist)
        assert p["sums"]["_duration"] == pytest.approx(dur)
        assert p["card"] + p["cash"] + p["rules"]["reversal"] == p["rows"]
        assert set(p["sums"]) == {"trip_distance", "fare_amount", "_duration", "_fpm"}


def test_a_trip_cube_with_no_place_has_no_place_hour_day(spark: SparkSession, taxi: int) -> None:
    plan = taxi_plan(taxi) | {"dataset": "taxi_cube", "place": ""}
    spark.table("local.ceap.ds_taxi_cube").writeTo("local.ceap.ds_taxi_nowhere").using(
        "iceberg"
    ).createOrReplace()
    plan["dataset"] = "taxi_nowhere"
    args = ["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"]
    run(args, FakeDb(), spark)
    grains = spark.table("local.ceap.ds_taxi_nowhere__cube").select("grain").distinct()
    names = {r[0] for r in grains.collect()}
    assert "place_hour_day" not in names and "place_day" in names


def test_a_zone_id_read_as_a_decimal_is_written_as_its_whole_number(spark: SparkSession) -> None:
    t = datetime(2016, 3, 1, 8, 0)
    rows = [(t, 161.0), (t, 161.0), (t, 4.0), (t, None)]
    df = spark.createDataFrame(rows, "pickup timestamp, zone double")
    df.withColumn("_dataset_version", sf.lit(1)).writeTo("local.ceap.ds_fhv_cube").using(
        "iceberg"
    ).createOrReplace()
    plan = {"dataset": "fhv_cube", "version": 1, "rows": 4, "shape": "trip", "time": "pickup"}
    plan["place"] = "zone"
    body = run(
        ["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], FakeDb(), spark
    )
    cells = spark.table("local.ceap.ds_fhv_cube__cube").where("grain = 'place_band'")
    places = {
        r["place"]: r["rows"]
        for r in cells.groupBy("place").agg(sf.sum("rows").alias("rows")).collect()
    }
    assert places == {"161": 2, "4": 1, "": 1}
    assert body["placeIds"] == "whole"


def test_a_cube_whose_totals_differ_from_the_version_writes_nothing(
    spark: SparkSession, taxi: int
) -> None:
    db = FakeDb()
    plan = taxi_plan(taxi + 5) | {"dataset": "taxi_cube"}
    with pytest.raises(CountsDoNotMatchError, match="counts do not match"):
        run(["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], db, spark)
    item = db.items[("CUBE#taxi_cube", "VERSION#000001")]
    assert item["status"]["S"] == "failed"
    assert "the cube holds 400 rows, the version 405" in json.loads(item["body"]["S"])["reason"]


def test_a_snapshot_cube_finds_a_column_not_set_while_tenure_is_zero(spark: SparkSession) -> None:
    rows = []
    for i in range(200):
        tenure = 0 if i < 11 else 1 + i % 60
        total = None if tenure == 0 else 20.0 * tenure
        rows.append(
            (
                f"c{i}",
                ["Month-to-month", "One year", "Two year"][i % 3],
                tenure,
                50.0 + i % 30,
                total,
                i % 4 == 0,
            )
        )
    df = spark.createDataFrame(
        rows, ["customer_id", "contract", "tenure", "monthly_charges", "total_charges", "churn"]
    )
    df.withColumn("_dataset_version", sf.lit(1)).writeTo("local.ceap.ds_telco_cube").using(
        "iceberg"
    ).createOrReplace()
    plan = {
        "dataset": "telco_cube",
        "version": 1,
        "rows": 200,
        "shape": "snapshot",
        "tenure": "tenure",
        "outcome": "churn",
        "outcomeValue": "true",
        "measures": ["monthly_charges"],
        "empty": ["total_charges"],
        "segments": ["contract"],
        "byValue": ["contract"],
        "when": ["contract", "tenure"],
    }
    db = FakeDb()
    body = run(["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], db, spark)
    assert body["rows"] == 200
    cube = spark.table("local.ceap.ds_telco_cube__cube")
    when = {(r["kind"], r["band"]): r for r in cube.where("grain = 'when'").collect()}
    assert when[("tenure", "0")]["empties"]["total_charges"] == 11 == when[("tenure", "0")]["rows"]
    seg = (
        cube.where("grain = 'segment' AND kind = 'contract'")
        .groupBy("band")
        .agg(sf.sum("outcome"))
        .collect()
    )
    assert sum(r[1] for r in seg) == 50
    bands = cube.where("grain = 'base'").collect()
    at_risk = sum(r["outcome_sums"]["monthly_charges"] for r in bands)
    assert at_risk == sum(50.0 + i % 30 for i in range(200) if i % 4 == 0)
    assert "customer_id" not in {r["kind"] for r in cube.collect()}


def test_a_snapshot_cube_derives_tenure_from_the_signup_date(spark: SparkSession) -> None:
    from datetime import date

    rows = [
        ("a", date(2024, 1, 15), date(2024, 4, 20), True),
        ("b", date(2024, 1, 10), None, False),
        ("c", date(2025, 1, 1), None, False),
    ]
    df = spark.createDataFrame(rows, ["customer_id", "signup_date", "churn_date", "churned"])
    df.withColumn("_dataset_version", sf.lit(1)).writeTo("local.ceap.ds_telco_derived").using(
        "iceberg"
    ).createOrReplace()
    plan = {
        "dataset": "telco_derived",
        "version": 1,
        "rows": 3,
        "shape": "snapshot",
        "tenure": "_tenure",
        "tenureFrom": "signup_date",
        "tenureTo": "churn_date",
        "outcome": "churned",
        "outcomeValue": "true",
    }
    run(["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], FakeDb(), spark)
    cube = spark.table("local.ceap.ds_telco_derived__cube")
    bands = {r["band"]: r["rows"] for r in cube.where("grain = 'base'").collect()}
    assert bands == {"1-12": 2, "0": 1}


def test_order_lines_count_on_their_orders_purchase_date(spark: SparkSession) -> None:
    orders = [("o1", "2017-03-05 10:00:00"), ("o2", "2018-07-01 09:00:00")]
    spark.createDataFrame(orders, ["order_id", "order_purchase_timestamp"]).withColumn(
        "_dataset_version", sf.lit(1)
    ).writeTo("local.ceap.ds_shop_orders").using("iceberg").createOrReplace()
    lines = [
        ("o1", "2020-04-09 00:00:00", 10.0),
        ("o1", "2017-03-10 00:00:00", 20.0),
        ("o2", "2018-07-04 00:00:00", 30.0),
    ]
    spark.createDataFrame(lines, ["order_id", "shipping_limit_date", "price"]).withColumn(
        "_dataset_version", sf.lit(1)
    ).writeTo("local.ceap.ds_shop_lines").using("iceberg").createOrReplace()
    plan = {
        "dataset": "shop_lines",
        "version": 1,
        "rows": 3,
        "shape": "transaction",
        "time": "shipping_limit_date",
        "amount": "price",
        "measures": ["price"],
        "timeFrom": {
            "dataset": "shop_orders",
            "version": 1,
            "key": "order_id",
            "column": "order_purchase_timestamp",
        },
    }
    body = run(
        ["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], FakeDb(), spark
    )
    assert body["rows"] == 3
    assert body["timeFrom"] == "shop_orders.order_purchase_timestamp"
    cube = spark.table("local.ceap.ds_shop_lines__cube").where("grain = 'base'")
    months: dict[str, int] = {}
    for r in cube.collect():
        months[r["month"]] = months.get(r["month"], 0) + r["rows"]
    assert months == {"2017-03": 2, "2018-07": 1}


def test_a_log_cube_says_its_runs_repeat(spark: SparkSession) -> None:
    rows = []
    for run_id in (1, 2, 3):
        start = datetime(2008, 11, 9) + timedelta(days=10 * (run_id - 1))
        for i in range(60):
            rows.append(
                (
                    start + timedelta(hours=i % 20),
                    "dfs",
                    "INFO" if i % 5 else "WARN",
                    f"E{i % 4}",
                    run_id,
                )
            )
    df = spark.createDataFrame(rows, ["event_time", "source", "level", "template_id", "_run"])
    df.withColumn("_dataset_version", sf.lit(1)).writeTo("local.ceap.ds_logs_cube").using(
        "iceberg"
    ).createOrReplace()
    plan = {
        "dataset": "logs_cube",
        "version": 1,
        "rows": 180,
        "shape": "log",
        "time": "event_time",
        "level": "level",
        "source": "source",
        "template": "template_id",
        "partition": "_run",
    }
    db = FakeDb()
    body = run(["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], db, spark)
    assert body["repeats"] == {"copies": 3, "days": 0.8, "parts": ["1", "2", "3"]}
    again = run(["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], db, spark)
    assert again["rows"] == 180 and again["parts"] == []


def test_a_transaction_cube_with_an_hour_index_has_no_calendar(spark: SparkSession) -> None:
    rows = [
        (i % 30, "TRANSFER" if i % 2 else "PAYMENT", float(i * 37 % 5000), i % 9 == 0)
        for i in range(90)
    ]
    df = spark.createDataFrame(rows, ["step", "type", "amount", "is_fraud"])
    df.withColumn("_dataset_version", sf.lit(1)).writeTo("local.ceap.ds_pay_cube").using(
        "iceberg"
    ).createOrReplace()
    plan = {
        "dataset": "pay_cube",
        "version": 1,
        "rows": 90,
        "shape": "transaction",
        "time": "step",
        "timeKind": "index",
        "type": "type",
        "amount": "amount",
        "outcome": "is_fraud",
        "outcomeValue": "true",
        "measures": ["amount"],
    }
    run(["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], FakeDb(), spark)
    cube = spark.table("local.ceap.ds_pay_cube__cube")
    assert {r["month"] for r in cube.collect()} == {""}
    assert {r["day"] for r in cube.where("grain = 'day'").collect()} == {"0", "1"}
    bands = {r["band"] for r in cube.where("grain = 'band'").collect()}
    assert "0" in bands and "1000.00 to 10000.00" in bands
    types = cube.where("grain = 'type'").collect()
    assert all(len(r["digests"]["amount"]) == 9 for r in types)
    assert cube.where("grain = 'base'").first()["digests"]["amount"] == []  # type: ignore[index]
    one = cube.where("grain = 'type' AND kind = 'TRANSFER'").first()
    median = quantile([(x["m"], x["w"]) for x in one["digests"]["amount"]], 0.5)  # type: ignore[index]
    transfer = sorted(float(i * 37 % 5000) for i in range(90) if i % 2)
    assert median == pytest.approx(transfer[len(transfer) // 2], rel=0.15)
    total = cube.where("grain = 'total'").collect()
    assert len(total) == 1 and total[0]["rows"] == 90 and len(total[0]["digests"]["amount"]) == 9


def test_a_rule_on_a_column_the_table_lacks_names_no_row(spark: SparkSession, taxi: int) -> None:
    plan = taxi_plan(taxi) | {
        "end": "",
        "rules": [
            *TAXI_RULES,
            {
                "name": "ride over 24 hours",
                "kind": "error",
                "column": "_duration",
                "op": ">",
                "value": 86400,
            },
        ],
    }
    body = run(
        ["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], FakeDb(), spark
    )
    assert body["rules"]["ride over 24 hours"] == 0 and body["rows"] == taxi


def test_a_plan_refuses_unsafe_names() -> None:
    base = {"dataset": "x_cube", "version": 1, "rows": 1, "shape": "trip"}
    with pytest.raises(ValueError, match="not a column name"):
        read_plan(base | {"place": "a; DROP"})
    with pytest.raises(ValueError, match="not a cube shape"):
        read_plan(base | {"shape": "graph"})
    with pytest.raises(ValueError, match="not a rule"):
        read_plan(
            base
            | {"rules": [{"name": "x", "kind": "error", "column": "a", "op": "!=", "value": 1}]}
        )
    with pytest.raises(ValueError, match="not a code"):
        read_plan(base | {"outcomeValue": "'; --"})
    with pytest.raises(ValueError, match="calendar, index, day_number"):
        read_plan(base | {"timeKind": "week"})


def test_digests_merge_to_the_same_median() -> None:
    a = from_quantiles([float(v) for v in range(11)], 100)
    b = from_quantiles([float(v) + 10 for v in range(11)], 100)
    assert len(a) == len(GRID) - 2 and sum(w for _, w in a) == pytest.approx(100)
    assert [quantile(a, p) for p in GRID[1:-1]] == pytest.approx([float(v) for v in range(1, 10)])
    merged = merge([*a, *b])
    assert quantile(merged, 0.5) == pytest.approx(10, abs=0.5)
    assert sum(w for _, w in merged) == pytest.approx(200)
    assert quantile([], 0.5) is None and merge([]) == [] and from_quantiles(None, 3) == []


def test_a_cube_built_before_a_new_measure_gets_its_column(spark: SparkSession, taxi: int) -> None:
    args = ["--plan", json.dumps(taxi_plan(taxi)), "--state_table", "t", "--catalog", "local"]
    run(args, FakeDb(), spark)
    spark.sql("ALTER TABLE local.ceap.ds_taxi_cube__cube DROP COLUMN impossible")
    run(args, FakeDb(), spark)
    cube = spark.table("local.ceap.ds_taxi_cube__cube").where("grain = 'month'")
    assert cube.agg(sf.sum("impossible")).first()[0] == 9  # type: ignore[index]


def test_a_copy_may_name_a_few_rare_lines_with_another_template() -> None:
    first = {"t1": 99_950, "other": 50}
    later = {"t1": 99_950, "t9": 50}
    assert same_copy(first, later)
    assert not same_copy(first, {"t1": 99_000, "t9": 1_000})
    assert not same_copy(first, {"t1": 99_950})


def test_a_likely_refund_is_kept_out_of_the_story_but_is_not_impossible(
    spark: SparkSession,
) -> None:
    from ceap_jobs.cube.frame import add_rules

    plan = read_plan(
        {
            "dataset": "card_cube",
            "version": 1,
            "rows": 3,
            "shape": "transaction",
            "rules": [
                {
                    "name": "negative amount, likely a refund or reversal",
                    "kind": "refund",
                    "column": "amount",
                    "op": "<",
                    "value": 0,
                }
            ],
        }
    )
    df = add_rules(spark.createDataFrame([(-5.0,), (12.0,), (30.0,)], ["amount"]), plan)
    rows = sorted(df.select("amount", "_clean", "_impossible").collect())
    assert [(r["_clean"], r["_impossible"]) for r in rows] == [
        (False, False),
        (True, False),
        (True, False),
    ]


def test_a_measurement_cube_reads_day_numbers_and_sums_each_element_by_day(
    spark: SparkSession,
) -> None:
    rows = []
    for d in range(40):
        day = int((datetime(2023, 1, 1) + timedelta(days=d)).strftime("%Y%m%d"))
        for station in ("S1", "S2"):
            rows.append((station, day, "TMAX", 100 + d))
            rows.append((station, day, "PRCP", 5 if d % 4 == 0 else 0))
    df = spark.createDataFrame(rows, ["id", "date", "element", "data_value"])
    df.withColumn("_dataset_version", sf.lit(1)).writeTo("local.ceap.ds_wx_cube").using(
        "iceberg"
    ).createOrReplace()
    plan = {
        "dataset": "wx_cube",
        "version": 1,
        "rows": len(rows),
        "shape": "measurement",
        "time": "date",
        "timeKind": "day_number",
        "type": "element",
        "place": "id",
        "measures": ["data_value"],
    }
    db = FakeDb()
    run(["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], db, spark)
    cube = spark.table("local.ceap.ds_wx_cube__cube")
    one = cube.where("grain = 'base' AND kind = 'TMAX' AND day = '2023-01-03'").first()
    assert one is not None and one["month"] == "2023-01"
    assert one["sums"]["data_value"] == 204.0 and one["counts"]["data_value"] == 2
    rain = cube.where("grain = 'kind' AND kind = 'PRCP'").first()
    assert rain is not None and rain["positives"]["data_value"] == 20
    assert len(rain["digests"]["data_value"]) == 9
    months = {(r["month"], r["kind"]) for r in cube.where("grain = 'month'").collect()}
    assert months == {
        ("2023-01", "TMAX"),
        ("2023-01", "PRCP"),
        ("2023-02", "TMAX"),
        ("2023-02", "PRCP"),
    }
    assert db.body("CUBE#wx_cube")["rows"] == len(rows)
