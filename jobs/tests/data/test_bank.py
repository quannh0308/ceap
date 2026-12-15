import csv
from pathlib import Path

import pytest

from ceap_jobs.data.__main__ import main
from ceap_jobs.data.bank import ACCOUNTS, CARDS, CLIENTS, TRANSACTIONS, luhn_total, write_bank
from ceap_jobs.personal.detect import detect, is_phone

EXPECTED = {
    "bank_clients.csv": {
        "ho_ten": "name",
        "so_dien_thoai": "phone",
        "cccd": "citizen_id",
        "birth_number": "birth_code",
        "dia_chi": "address",
    },
    "bank_accounts.csv": {"account_number": "account_number"},
    "bank_transactions.csv": {},
    "bank_cards.csv": {"card_number": "card_number"},
}


@pytest.fixture(scope="module")
def tables(tmp_path_factory: pytest.TempPathFactory) -> dict[str, list[dict[str, str]]]:
    out = tmp_path_factory.mktemp("bank")
    found = {}
    for path in write_bank(out):
        with path.open(encoding="utf-8", newline="") as handle:
            found[path.name] = list(csv.DictReader(handle))
    return found


def test_counts(tables: dict[str, list[dict[str, str]]]) -> None:
    sizes = {name: len(rows) for name, rows in tables.items()}
    assert sizes == {
        "bank_clients.csv": CLIENTS,
        "bank_accounts.csv": ACCOUNTS,
        "bank_transactions.csv": TRANSACTIONS,
        "bank_cards.csv": CARDS,
    }


def test_every_personal_column_is_found_with_its_kind(
    tables: dict[str, list[dict[str, str]]],
) -> None:
    for name, rows in tables.items():
        found = {}
        for column in rows[0]:
            finding = detect(column, [r[column] for r in rows])
            if finding:
                found[column] = finding.kind
        assert found == EXPECTED[name], name


def test_phones_use_both_forms_and_carry_typos(tables: dict[str, list[dict[str, str]]]) -> None:
    phones = [r["so_dien_thoai"] for r in tables["bank_clients.csv"]]
    assert any(p.startswith("+84") for p in phones)
    assert any(p.startswith("0") for p in phones)
    broken = sum(1 for p in phones if not is_phone(p)) / len(phones)
    assert 0.005 < broken < 0.04


def test_cards_pass_luhn_and_names_have_accents(tables: dict[str, list[dict[str, str]]]) -> None:
    assert all(luhn_total(r["card_number"]) % 10 == 0 for r in tables["bank_cards.csv"])
    assert any("ễ" in r["ho_ten"] or "ầ" in r["ho_ten"] for r in tables["bank_clients.csv"])


def test_some_transactions_are_fraud(tables: dict[str, list[dict[str, str]]]) -> None:
    fraud = sum(int(r["is_fraud"]) for r in tables["bank_transactions.csv"])
    assert 50 < fraud < 300


def test_the_command_writes_the_tables(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    main(["bank", str(tmp_path), "--seed", "1"])
    assert len(capsys.readouterr().out.splitlines()) == 4
