import csv
import json
import random
from collections.abc import Callable, Iterator
from datetime import datetime, timedelta
from pathlib import Path

from ceap_jobs.data.taxi import write_taxi_trips

RETAIL_ROWS = 3000
OLIST_ROWS = 2000
PAYSIM_ROWS = 5000
EMPTY_DESCRIPTION_SHARE = 0.02
KNOWN_GAPS_NAME = "known_gaps.json"
CONTACTS_NAME = "olist_contacts.csv"
CONTACTS_HEADER = ["order_id", "customer_id", "email"]
REFERENCE_NAME = "retail_catalog.csv"
REFERENCE_HEADER = ["StockCode", "CatalogText"]
PACK_SIZES = [1, 2, 4, 6, 12, 24]
WAREHOUSES = ["the north warehouse", "the south warehouse", "a partner supplier"]
SIMULATOR_DOMAIN = "simulator.amazonses.com"

RETAIL_HEADER = [
    "Invoice",
    "StockCode",
    "Description",
    "Quantity",
    "InvoiceDate",
    "Price",
    "Customer ID",
    "Country",
]
OLIST_HEADER = [
    "order_id",
    "customer_id",
    "order_status",
    "order_purchase_timestamp",
    "order_delivered_customer_date",
    "review_score",
]
PAYSIM_HEADER = [
    "step",
    "type",
    "amount",
    "nameOrig",
    "oldbalanceOrg",
    "newbalanceOrig",
    "nameDest",
    "oldbalanceDest",
    "newbalanceDest",
    "isFraud",
    "isFlaggedFraud",
]

COLORS = ["WHITE", "RED", "BLUE", "PINK", "GREEN", "IVORY", "BLACK", "ZINC", "GOLD", "SILVER"]
THINGS = ["HEART", "STAR", "BIRD", "FLOWER", "SPOT", "STRIPE", "VINTAGE", "RETRO", "LACE", "WOOD"]
ITEMS = ["T-LIGHT HOLDER", "MUG", "BAG", "CLOCK", "LANTERN", "CUSHION", "BOX", "SIGN", "FRAME"]
COUNTRIES = ["United Kingdom"] * 8 + ["France", "Germany", "EIRE", "Spain", "Netherlands"]
RETAIL_START = datetime(2010, 12, 1, 7, 45)
OLIST_START = datetime(2017, 1, 1)
OLIST_STATUSES = ["delivered"] * 18 + ["shipped", "canceled"]
PAYSIM_TYPES = ["PAYMENT", "TRANSFER", "CASH_OUT", "DEBIT", "CASH_IN"]

Row = list[str]


def generate_fixtures(out_dir: Path, seed: int = 42) -> list[Path]:
    out_dir.mkdir(parents=True, exist_ok=True)
    builders: list[tuple[str, Row, Callable[[random.Random], Iterator[Row]]]] = [
        ("online_retail.csv", RETAIL_HEADER, build_retail_rows),
        ("olist_orders.csv", OLIST_HEADER, build_olist_rows),
        ("paysim.csv", PAYSIM_HEADER, build_paysim_rows),
    ]
    paths = []
    for name, header, build in builders:
        path = out_dir / name
        write_csv(path, header, build(random.Random(f"{seed}:{name}")))
        paths.append(path)
    paths.append(write_contacts(out_dir))
    paths.append(write_reference(out_dir, random.Random(f"{seed}:{REFERENCE_NAME}")))
    paths.append(write_known_gaps(out_dir))
    paths.append(write_taxi_trips(out_dir, seed))
    return paths


def write_contacts(out_dir: Path) -> Path:
    path = out_dir / CONTACTS_NAME
    with (out_dir / "olist_orders.csv").open(encoding="utf-8", newline="") as handle:
        orders = list(csv.DictReader(handle))
    rows = (
        [row["order_id"], row["customer_id"], f"success+{n}@{SIMULATOR_DOMAIN}"]
        for n, row in enumerate(orders)
    )
    write_csv(path, CONTACTS_HEADER, rows)
    return path


def write_reference(out_dir: Path, rng: random.Random) -> Path:
    path = out_dir / REFERENCE_NAME
    with (out_dir / "online_retail.csv").open(encoding="utf-8", newline="") as handle:
        rows_in = csv.DictReader(handle)
        described = {row["StockCode"]: row["Description"] for row in rows_in if row["Description"]}
    rows = (
        [
            code,
            f"Catalog entry {code}. Product name: {described[code].title()}. "
            f"Sold in packs of {rng.choice(PACK_SIZES)}, shipped from {rng.choice(WAREHOUSES)}.",
        ]
        for code in sorted(described)
    )
    write_csv(path, REFERENCE_HEADER, rows)
    return path


def write_known_gaps(out_dir: Path) -> Path:
    path = out_dir / KNOWN_GAPS_NAME
    counts = {
        "catalog-fill": count_blank_subjects(out_dir / "online_retail.csv"),
        "review-request": count_unreviewed_orders(out_dir / "olist_orders.csv"),
    }
    path.write_text(json.dumps(counts, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    return path


def count_blank_subjects(path: Path) -> int:
    with path.open(encoding="utf-8", newline="") as handle:
        return len({row["StockCode"] for row in csv.DictReader(handle) if not row["Description"]})


def count_unreviewed_orders(path: Path) -> int:
    with path.open(encoding="utf-8", newline="") as handle:
        return len({row["order_id"] for row in csv.DictReader(handle) if not row["review_score"]})


def write_csv(path: Path, header: Row, rows: Iterator[Row]) -> None:
    with path.open("w", encoding="utf-8", newline="") as handle:
        writer = csv.writer(handle, lineterminator="\n")
        writer.writerow(header)
        writer.writerows(rows)


def build_catalog(rng: random.Random, size: int) -> list[tuple[str, str, float]]:
    names = sorted({f"{c} {t} {i}" for c in COLORS for t in THINGS for i in ITEMS})
    picked = rng.sample(names, size)
    return [
        (str(20000 + n * 7), name, round(rng.uniform(0.4, 12.0), 2))
        for n, name in enumerate(picked)
    ]


def build_retail_rows(rng: random.Random) -> Iterator[Row]:
    catalog = build_catalog(rng, 400)
    empty = set(rng.sample(range(RETAIL_ROWS), round(RETAIL_ROWS * EMPTY_DESCRIPTION_SHARE)))
    invoice, when, customer = 489434, RETAIL_START, ""
    for n in range(RETAIL_ROWS):
        if n == 0 or rng.random() < 0.15:
            invoice += 1
            when += timedelta(minutes=rng.randint(1, 240))
            customer = "" if rng.random() < 0.2 else f"{rng.randint(12346, 18287)}.0"
        code, description, price = rng.choice(catalog)
        yield [
            str(invoice),
            code,
            "" if n in empty else description,
            str(rng.choice([1, 2, 3, 4, 6, 12, 24])),
            when.strftime("%Y-%m-%d %H:%M:%S"),
            f"{price:.2f}",
            customer,
            rng.choice(COUNTRIES),
        ]


def build_olist_rows(rng: random.Random) -> Iterator[Row]:
    for _ in range(OLIST_ROWS):
        bought = OLIST_START + timedelta(seconds=rng.randint(0, 600 * 86400))
        status = rng.choice(OLIST_STATUSES)
        hours = rng.randint(48, 600)
        delivered = bought + timedelta(hours=hours)
        score = str(rng.choices([1, 2, 3, 4, 5], weights=[10, 3, 8, 19, 60])[0])
        reviewed = status == "delivered" and rng.random() < 0.95 - 0.5 * (hours - 48) / 552
        yield [
            rng.randbytes(16).hex(),
            rng.randbytes(16).hex(),
            status,
            bought.strftime("%Y-%m-%d %H:%M:%S"),
            delivered.strftime("%Y-%m-%d %H:%M:%S") if status == "delivered" else "",
            score if reviewed else "",
        ]


def build_paysim_rows(rng: random.Random) -> Iterator[Row]:
    for n in range(PAYSIM_ROWS):
        kind = rng.choice(PAYSIM_TYPES)
        amount = round(rng.lognormvariate(10, 1.5), 2)
        fraud = kind in ("TRANSFER", "CASH_OUT") and rng.random() < 0.03
        old_orig = round(amount + rng.uniform(0, 50000), 2) if fraud or rng.random() < 0.6 else 0.0
        new_orig = 0.0 if fraud else max(round(old_orig - amount, 2), 0.0)
        old_dest = round(rng.uniform(0, 200000), 2) if kind != "PAYMENT" else 0.0
        new_dest = round(old_dest + amount, 2) if kind != "PAYMENT" else 0.0
        dest = ("M" if kind == "PAYMENT" else "C") + str(rng.randint(10**8, 10**10 - 1))
        yield [
            str(1 + n * 743 // PAYSIM_ROWS),
            kind,
            f"{amount:.2f}",
            "C" + str(rng.randint(10**8, 10**10 - 1)),
            f"{old_orig:.2f}",
            f"{new_orig:.2f}",
            dest,
            f"{old_dest:.2f}",
            f"{new_dest:.2f}",
            "1" if fraud else "0",
            "1" if fraud and kind == "TRANSFER" and amount > 200000 else "0",
        ]
