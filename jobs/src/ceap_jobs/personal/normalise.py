import re
import unicodedata
from collections.abc import Callable

VERSION = 1
DIGITS = re.compile(r"\D+")
SPACES = re.compile(r"\s+")


def keep_digits(value: str) -> str:
    return DIGITS.sub("", value)


def normalise_phone(value: str) -> str:
    digits = keep_digits(value)
    return "84" + digits[1:] if digits.startswith("0") else digits


def normalise_name(value: str) -> str:
    text = value.strip().lower().replace("đ", "d")
    text = "".join(c for c in unicodedata.normalize("NFD", text) if not unicodedata.combining(c))
    return SPACES.sub(" ", text)


def normalise_account(value: str) -> str:
    return SPACES.sub("", value).upper()


def normalise_text(value: str) -> str:
    return SPACES.sub(" ", value.strip().lower())


NORMALISERS: dict[str, Callable[[str], str]] = {
    "name": normalise_name,
    "phone": normalise_phone,
    "citizen_id": keep_digits,
    "birth_code": keep_digits,
    "account_number": normalise_account,
    "card_number": keep_digits,
    "email": normalise_text,
    "ip": normalise_text,
    "birth_date": normalise_text,
    "address": normalise_text,
}


def name_normaliser(kind: str) -> str:
    return f"{kind}@{VERSION}"


def normalise(kind: str, value: str) -> str:
    return NORMALISERS[kind](value)
