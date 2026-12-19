import json
from datetime import UTC, date, datetime, timedelta
from pathlib import Path
from typing import Any

import numpy as np
import pandas as pd
import pyarrow as pa
import pyarrow.parquet as pq
from pyspark.sql import DataFrame, SparkSession

from ceap_jobs.find.common import BODIES, PROFILE_COLUMNS, STAMP, Columns

DIR = Path(__file__).parent / "fixtures"
SEED = 48
ZONES = ("161", "162", "186", "230", "236", "237")
START = date(2015, 6, 1)
WEEKS = 26
SPIKE_PLACE, SPIKE_DAY, SPIKE_HOUR, SPIKE_TIMES = "237", "2015-10-14", 18, 6.0
STEP_DAY, STEP_SHARE = "2015-09-01", 0.8
LOG_WEEKS = 13
CARDS = 120
OUTLIERS = ("card-117", "card-118", "card-119")
VERSION = 3
NO_VECTOR = "read.parquet.vectorization.enabled"

ARROW: dict[str, pa.DataType] = {
    "int": pa.int32(),
    "bigint": pa.int64(),
    "double": pa.float64(),
    "string": pa.string(),
    "boolean": pa.bool_(),
    "timestamp": pa.timestamp("us", tz="UTC"),
    "date": pa.date32(),
}

CUBE_COLUMNS: list[tuple[str, pa.DataType]] = [
    ("_dataset_version", pa.int32()),
    ("_part", pa.string()),
    ("grain", pa.string()),
    ("month", pa.string()),
    ("day", pa.string()),
    ("day_type", pa.string()),
    ("place", pa.string()),
    ("kind", pa.string()),
    ("hour", pa.int32()),
    ("rows", pa.int64()),
    ("clean_rows", pa.int64()),
    ("outcome", pa.int64()),
    ("sums", pa.map_(pa.string(), pa.float64())),
]


def arrow_schema(columns: Columns) -> pa.Schema:
    return pa.schema([(n, ARROW[t]) for n, t in columns])


def day_type(d: date) -> str:
    return "weekend" if d.weekday() >= 5 else "weekday"


def trip_rides(rng: np.random.Generator, zone: int, d: date, hour: int) -> int:
    base = 20 + 15 * zone
    daily = 1.0 + 0.8 * np.sin((hour - 6) / 24 * 2 * np.pi)
    weekly = 0.7 if d.weekday() >= 5 else 1.0
    step = STEP_SHARE if d.isoformat() >= STEP_DAY else 1.0
    return int(max(0.0, rng.normal(base * daily * weekly * step, 3.0)))


def place_hour_day() -> pd.DataFrame:
    rng = np.random.default_rng(SEED)
    rows: list[dict[str, Any]] = []
    for offset in range(WEEKS * 7):
        d = START + timedelta(days=offset)
        for z, zone in enumerate(ZONES):
            for hour in range(24):
                n = trip_rides(rng, z, d, hour)
                spike = zone == SPIKE_PLACE and d.isoformat() == SPIKE_DAY
                n = int(n * SPIKE_TIMES) if spike and hour == SPIKE_HOUR else n
                speed = 12.0 - 4.0 * (n / 120)
                sums = {"trip_distance": n * 2.1, "duration_minutes": n * 2.1 / speed * 60}
                rows.append(cube_row("place_hour_day", d, zone, "", hour, n, 0, sums))
    return pd.DataFrame(rows)


def cube_row(
    grain: str, d: date, place: str, kind: str, hour: int, n: int, outcome: int, sums: Any
) -> dict[str, Any]:
    return {
        "_dataset_version": VERSION,
        "_part": "",
        "grain": grain,
        "month": d.strftime("%Y-%m"),
        "day": d.isoformat(),
        "day_type": day_type(d),
        "place": place,
        "kind": kind,
        "hour": hour,
        "rows": n,
        "clean_rows": n,
        "outcome": outcome,
        "sums": list(sums.items()),
    }


def transaction_day() -> pd.DataFrame:
    rng = np.random.default_rng(SEED + 1)
    rows = []
    for offset in range(400):
        d = START + timedelta(days=offset)
        n = int(rng.normal(900 if d.weekday() < 5 else 600, 30))
        fraud = int(rng.binomial(n, 0.0042))
        rows.append(cube_row("day", d, "", "", 0, n, fraud, {"amount": n * 41.5}))
    return pd.DataFrame(rows)


def log_hour_level() -> pd.DataFrame:
    rng = np.random.default_rng(SEED + 2)
    rows = []
    for offset in range(LOG_WEEKS * 7):
        d = START + timedelta(days=offset)
        for hour in range(24):
            for level, mean in (("INFO", 5000), ("WARN", 120), ("ERROR", 9)):
                n = int(rng.poisson(mean))
                rows.append(cube_row("hour_level", d, "", level, hour, n, 0, {}))
    return pd.DataFrame(rows)


def card_profiles() -> tuple[pd.DataFrame, pd.DataFrame]:
    rng = np.random.default_rng(SEED + 3)
    centres = [(0.7, 0.1, 0.9), (0.2, 0.6, 0.4), (0.1, 0.2, 0.1)]
    rows, labels = [], []
    for i in range(CARDS):
        key = f"card-{i:03d}"
        shares = np.array(centres[i % 3]) + rng.normal(0, 0.03, 3)
        if key in OUTLIERS:
            shares = np.array([0.98, 0.95, 0.02])
        for name, v in zip(("grocery_share", "night_share", "chip_share"), shares, strict=True):
            rows.append(
                {"entity_kind": "card", "entity_key": key, "measure": name, "value": float(v)}
            )
        labels.append({"entity_key": key, "label": key in OUTLIERS[:2]})
    return pd.DataFrame(rows), pd.DataFrame(labels)


def stamp_row(finder: str) -> dict[str, Any]:
    return {
        "_dataset_version": VERSION,
        "finder": finder,
        "run_id": "run-fixture",
        "judge_name": {
            "forecast": "wape_gain",
            "segments": "ari",
            "anomalies": "recall",
            "changes": "move",
            "hypotheses": "trap_held",
        }[finder],
        "judge_value": 0.9,
        "judge_bar": 0.8,
        "judge_passed": True,
        "code_version": "fixture",
        "written_at": datetime(2026, 12, 19, tzinfo=UTC),
    }


def output_rows() -> dict[str, list[dict[str, Any]]]:
    origin = datetime(2015, 11, 23, tzinfo=UTC)
    return {
        "forecast": [
            {
                "measure": "rides",
                "series": "237",
                "grain": "place_hour_day",
                "method": "xgboost",
                "band": "1-7",
                "origin": origin,
                "at": origin + timedelta(hours=42),
                "value": 151.0,
                "low": 132.0,
                "high": 168.0,
                "baseline": 140.0,
                "peak": True,
            },
        ],
        "segments": [
            {
                "row_kind": "group",
                "entity_kind": "card",
                "group_id": 0,
                "k": 3,
                "size": 40,
                "centre": json.dumps({"grocery_share": 0.7, "night_share": 0.1}),
                "name": None,
            },
            {
                "row_kind": "member",
                "entity_kind": "card",
                "group_id": 0,
                "k": 3,
                "size": 1,
                "entity_key": "card-000",
            },
        ],
        "anomalies": [
            {
                "row_kind": "time",
                "series": "237 at 18",
                "at": datetime(2015, 10, 14, 18, tzinfo=UTC),
                "value": 900.0,
                "expected": 150.0,
                "score": 9.5,
            },
            {
                "row_kind": "entity_summary",
                "entity_kind": "card",
                "flagged": 3,
                "eligible": 120,
                "sparse": 0,
                "label_share": 0.667,
                "overall_share": 0.0042,
            },
        ],
        "changes": [
            {
                "row_kind": "change",
                "measure": "rides",
                "grain": "month",
                "at": date(2015, 9, 1),
                "before": 100.0,
                "after": 80.0,
            },
            {
                "row_kind": "count_part",
                "measure": "rides",
                "grain": "month",
                "at": date(2015, 9, 1),
                "dimension": "place",
                "value": "237",
                "part": -4.0,
                "sum_check": 0.0,
            },
        ],
        "hypotheses": [
            {
                "hypothesis_id": "h1",
                "claim": "Weekday evening rides in zone 237 fell faster.",
                "kind": "compare",
                "checks": "[]",
                "verdict": "held",
                "effect": -0.12,
                "min_effect": 0.05,
                "text": "After July 2015 weekday evening rides fell 12%.",
                "novel": True,
                "model_id": "sonnet",
            },
        ],
    }


def write(df: pd.DataFrame, name: str, schema: pa.Schema) -> None:
    table = pa.Table.from_pandas(df, schema=schema, preserve_index=False)
    pq.write_table(table, DIR / f"{name}.parquet", compression="snappy")


def write_all() -> None:
    DIR.mkdir(exist_ok=True)
    cube = pa.schema(CUBE_COLUMNS)
    write(place_hour_day(), "cube_place_hour_day", cube)
    write(transaction_day(), "cube_day", cube)
    write(log_hour_level(), "cube_hour_level", cube)
    profiles, labels = card_profiles()
    profiles = profiles.assign(
        _dataset_version=VERSION,
        run_id="run-fixture",
        code_version="fixture",
        written_at=datetime(2026, 12, 19, tzinfo=UTC),
    )
    write(profiles, "profiles", arrow_schema(PROFILE_COLUMNS))
    write(labels, "profile_labels", pa.schema([("entity_key", pa.string()), ("label", pa.bool_())]))
    for finder, rows in output_rows().items():
        df = pd.DataFrame([{**stamp_row(finder), **r} for r in rows])
        write(
            df.reindex(columns=[n for n, _ in STAMP + BODIES[finder]]),
            f"find_{finder}",
            arrow_schema(STAMP + BODIES[finder]),
        )
    facts = {
        "zones": ZONES,
        "start": START.isoformat(),
        "weeks": WEEKS,
        "spike": {"place": SPIKE_PLACE, "day": SPIKE_DAY, "hour": SPIKE_HOUR, "times": SPIKE_TIMES},
        "step": {"day": STEP_DAY, "share": STEP_SHARE},
        "log_weeks": LOG_WEEKS,
        "outliers": OUTLIERS,
        "version": VERSION,
    }
    (DIR / "facts.json").write_text(json.dumps(facts, indent=2) + "\n")


def load_cube(spark: SparkSession, table: str, *names: str) -> DataFrame:
    frames = [spark.read.parquet(str(DIR / f"{n}.parquet")) for n in names]
    df = frames[0]
    for f in frames[1:]:
        df = df.unionByName(f)
    df.writeTo(table).using("iceberg").tableProperty(NO_VECTOR, "false").createOrReplace()
    return df


def load_table(spark: SparkSession, table: str, name: str) -> DataFrame:
    df = spark.read.parquet(str(DIR / f"{name}.parquet"))
    df.writeTo(table).using("iceberg").tableProperty(NO_VECTOR, "false").createOrReplace()
    return df


if __name__ == "__main__":
    write_all()
