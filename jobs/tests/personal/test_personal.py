import json
from pathlib import Path
from typing import Any

import pytest

from ceap_jobs.personal.detect import detect, is_birth_code, is_iban, passes_luhn
from ceap_jobs.personal.hash import hash_value
from ceap_jobs.personal.normalise import normalise

CASES: dict[str, Any] = json.loads(
    (Path(__file__).parents[3] / "packs" / "testdata" / "personal-cases.json").read_text()
)


@pytest.mark.parametrize("case", CASES["detect"], ids=lambda c: c["column"])
def test_detect_finds_the_kind_of_each_case(case: dict[str, Any]) -> None:
    found = detect(case["column"], case["values"])
    assert (found.kind if found else "") == case["kind"]


@pytest.mark.parametrize("case", CASES["normalise"], ids=lambda c: f"{c['kind']}:{c['in']}")
def test_normalise_gives_one_form(case: dict[str, str]) -> None:
    assert normalise(case["kind"], case["in"]) == case["out"]


@pytest.mark.parametrize("case", CASES["hash"], ids=lambda c: c["in"])
def test_hash_matches_the_shared_cases(case: dict[str, str]) -> None:
    assert hash_value(case["key"].encode(), case["kind"], case["in"]) == case["out"]


def test_two_spellings_of_one_phone_share_a_hash() -> None:
    key = b"k"
    assert hash_value(key, "phone", "+84 912 345 678") == hash_value(key, "phone", "0912345678")


def test_a_finding_names_its_reason_and_normaliser() -> None:
    found = detect("phone", ["0912345678"] * 9 + ["call me"])
    assert found is not None
    assert found.normaliser == "phone@1"
    assert found.reason == "90% of 10 sampled values are phone numbers"


def test_below_the_share_falls_back_to_the_name() -> None:
    found = detect("phone", ["0912345678"] * 7 + ["n/a"] * 3)
    assert found is not None
    assert found.reason == "the column name says phone"


def test_a_pack_hint_marks_a_column() -> None:
    found = detect("so_cmt", ["x"], hint="citizen_id")
    assert found is not None
    assert found.kind == "citizen_id"


def test_empty_values_and_plain_columns_are_not_personal() -> None:
    assert detect("amount", ["", "  "]) is None


@pytest.mark.parametrize(
    ("value", "valid"),
    [
        ("706213", True),
        ("701332", False),
        ("7062131010", True),
        ("7062131011", False),
        ("x", False),
    ],
)
def test_birth_code_forms(value: str, valid: bool) -> None:
    assert is_birth_code(value) is valid


def test_check_digits() -> None:
    assert is_iban("GB82WEST12345698765432")
    assert not is_iban("GB83WEST12345698765432")
    assert passes_luhn("4111111111111111")
    assert not passes_luhn("4111111111111112")
