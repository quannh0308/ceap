import csv
import random
from datetime import date, datetime, timedelta
from pathlib import Path

TAXI_NAME = "taxi_trips.csv"
TAXI_START = date(2026, 1, 1)
TAXI_DAYS = 14
TAXI_ROWS_PER_DAY = 40
TAXI_SHORT_ROWS = 8
TAXI_MISSING = [9]
TAXI_SHORT = [4]
TAXI_HEADER = [
    "trip_id",
    "pickup_datetime",
    "dropoff_datetime",
    "passenger_count",
    "trip_distance",
    "fare_amount",
    "payment_type",
]

Row = list[str]


def count_day_rows(day: int, rng: random.Random, missing: list[int], short: list[int]) -> int:
    if day in missing:
        return 0
    if day in short:
        return TAXI_SHORT_ROWS
    return TAXI_ROWS_PER_DAY + rng.randint(-4, 4)


def build_trip(rng: random.Random, day: date, n: int) -> Row:
    start = datetime(day.year, day.month, day.day) + timedelta(seconds=rng.randint(0, 86000))
    minutes = rng.randint(3, 50)
    distance = round(minutes * rng.uniform(0.15, 0.45), 2)
    return [
        f"{day:%Y%m%d}-{n:04d}",
        start.strftime("%Y-%m-%d %H:%M:%S"),
        (start + timedelta(minutes=minutes)).strftime("%Y-%m-%d %H:%M:%S"),
        str(rng.randint(1, 4)),
        f"{distance:.2f}",
        f"{3.0 + distance * 2.5:.2f}",
        rng.choice(["card", "card", "cash"]),
    ]


def generate_taxi_trips(seed: int, days: int, missing: list[int], short: list[int]) -> list[Row]:
    rng = random.Random(f"{seed}:taxi")
    rows: list[Row] = []
    for day in range(days):
        current = TAXI_START + timedelta(days=day)
        count = count_day_rows(day, rng, missing, short)
        rows.extend(build_trip(rng, current, n) for n in range(count))
    return rows


def write_taxi_trips(out_dir: Path, seed: int) -> Path:
    path = out_dir / TAXI_NAME
    rows = generate_taxi_trips(seed, TAXI_DAYS, TAXI_MISSING, TAXI_SHORT)
    with path.open("w", encoding="utf-8", newline="") as handle:
        writer = csv.writer(handle, lineterminator="\n")
        writer.writerow(TAXI_HEADER)
        writer.writerows(rows)
    return path
