import csv
import json
from pathlib import Path

import pytest

from ceap_jobs.data.__main__ import main
from ceap_jobs.data.fixtures import (
    CONTACTS_HEADER,
    OLIST_HEADER,
    PAYSIM_HEADER,
    REFERENCE_HEADER,
    RETAIL_HEADER,
    generate_fixtures,
)

FIXTURES = Path(__file__).parent.parent.parent.parent / "fixtures"


def read_rows(path: Path) -> list[dict[str, str]]:
    with path.open(encoding="utf-8", newline="") as handle:
        return list(csv.DictReader(handle))


@pytest.fixture(scope="module")
def generated(tmp_path_factory: pytest.TempPathFactory) -> dict[str, Path]:
    out = tmp_path_factory.mktemp("fixtures")
    return {path.name: path for path in generate_fixtures(out)}


@pytest.mark.parametrize(
    ("name", "header", "rows"),
    [
        ("online_retail.csv", RETAIL_HEADER, 3000),
        ("olist_orders.csv", OLIST_HEADER, 2000),
        ("paysim.csv", PAYSIM_HEADER, 5000),
        ("olist_contacts.csv", CONTACTS_HEADER, 2000),
    ],
)
def test_fixture_shape(generated: dict[str, Path], name: str, header: list[str], rows: int) -> None:
    with generated[name].open(encoding="utf-8", newline="") as handle:
        assert next(csv.reader(handle)) == header
    assert len(read_rows(generated[name])) == rows


def test_rerun_is_byte_identical(generated: dict[str, Path], tmp_path: Path) -> None:
    for path in generate_fixtures(tmp_path, seed=42):
        assert path.read_bytes() == generated[path.name].read_bytes()


def test_other_seed_differs(generated: dict[str, Path], tmp_path: Path) -> None:
    for path in generate_fixtures(tmp_path, seed=7):
        assert path.read_bytes() != generated[path.name].read_bytes()


def test_about_two_percent_empty_descriptions(generated: dict[str, Path]) -> None:
    rows = read_rows(generated["online_retail.csv"])
    empty = sum(1 for row in rows if row["Description"] == "")
    assert 0.015 <= empty / len(rows) <= 0.025


def test_stock_code_has_one_description(generated: dict[str, Path]) -> None:
    seen: dict[str, set[str]] = {}
    for row in read_rows(generated["online_retail.csv"]):
        if row["Description"]:
            seen.setdefault(row["StockCode"], set()).add(row["Description"])
    assert all(len(names) == 1 for names in seen.values())


def test_paysim_has_fraud_only_on_transfer_and_cash_out(generated: dict[str, Path]) -> None:
    frauds = [row for row in read_rows(generated["paysim.csv"]) if row["isFraud"] == "1"]
    assert frauds
    assert {row["type"] for row in frauds} <= {"TRANSFER", "CASH_OUT"}


def test_olist_has_missing_reviews(generated: dict[str, Path]) -> None:
    rows = read_rows(generated["olist_orders.csv"])
    assert any(row["review_score"] == "" for row in rows)
    assert all(row["review_score"] in {"", "1", "2", "3", "4", "5"} for row in rows)


def test_every_order_has_one_simulator_contact(generated: dict[str, Path]) -> None:
    orders = read_rows(generated["olist_orders.csv"])
    contacts = read_rows(generated["olist_contacts.csv"])
    assert [row["order_id"] for row in contacts] == [row["order_id"] for row in orders]
    assert all(row["email"].endswith("@simulator.amazonses.com") for row in contacts)
    assert all(row["email"].startswith("success+") for row in contacts)
    assert len({row["email"] for row in contacts}) == len(contacts)


def test_committed_fixtures_match_generator(generated: dict[str, Path]) -> None:
    for name, path in generated.items():
        assert (FIXTURES / name).read_bytes() == path.read_bytes(), f"run make fixtures: {name}"


def test_main_writes_fixtures(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    main(["fixtures", str(tmp_path)])
    assert sorted(p.name for p in tmp_path.iterdir()) == [
        "known_gaps.json",
        "olist_contacts.csv",
        "olist_orders.csv",
        "online_retail.csv",
        "paysim.csv",
        "retail_catalog.csv",
        "taxi_trips.csv",
    ]
    assert "online_retail.csv" in capsys.readouterr().out


def test_known_gaps_count_the_subjects_with_a_gap(generated: dict[str, Path]) -> None:
    known = json.loads(generated["known_gaps.json"].read_text(encoding="utf-8"))
    assert known == {"catalog-fill": 57, "review-request": 751}


def test_reference_text_names_every_described_stock_code_once(generated: dict[str, Path]) -> None:
    with generated["retail_catalog.csv"].open(encoding="utf-8", newline="") as handle:
        assert next(csv.reader(handle)) == REFERENCE_HEADER
    reference = read_rows(generated["retail_catalog.csv"])
    retail = read_rows(generated["online_retail.csv"])
    described = {row["StockCode"]: row["Description"] for row in retail if row["Description"]}
    assert [row["StockCode"] for row in reference] == sorted(described)
    for row in reference:
        assert described[row["StockCode"]].title() in row["CatalogText"]
        assert row["CatalogText"].startswith(f"Catalog entry {row['StockCode']}.")
