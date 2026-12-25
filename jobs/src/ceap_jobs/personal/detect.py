import ipaddress
import json
import os
import re
from collections.abc import Callable
from dataclasses import dataclass
from functools import cache
from pathlib import Path
from typing import Any

from ceap_jobs.personal.normalise import keep_digits, name_normaliser

MIN_SHARE = 0.8
MIN_NAME_DISTINCT = 0.5
SAMPLE = 10_000
EMAIL = re.compile(r"^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$")
PHONE_VN = re.compile(r"^(0|\+?84)\d{9}$")
PHONE_E164 = re.compile(r"^\+\d{8,15}$")
PHONE_STRIP = re.compile(r"[\s().-]")
IBAN = re.compile(r"^[A-Z]{2}\d{2}[A-Z0-9]{11,30}$")
CARD = re.compile(r"^[\d -]{13,23}$")
NAME_WORD = re.compile(r"^[^\W\d_]+(['-][^\W\d_]+)*$")

NAME_HINTS = {"name", "fullname", "surname", "firstname", "lastname", "ho", "ten"}
NOT_A_PERSON = {
    "product",
    "category",
    "file",
    "brand",
    "city",
    "state",
    "street",
    "item",
    "dest",
    "orig",
}
BIRTH_HINTS = {"birth", "dob", "born", "sinh"}
ACCOUNT_HINTS = {"iban", "stk"}
HINTS: dict[str, set[str]] = {
    "email": {"email", "mail"},
    "phone": {"phone", "mobile", "tel", "sdt"},
    "address": {"address", "addr", "street", "chi"},
    "birth_date": {"dob", "birthday", "birthdate"},
    "citizen_id": {"cccd", "cmnd", "citizen", "national"},
}


NOT_PERSON_LEVEL = {
    "product",
    "category",
    "item",
    "brand",
    "merchant",
    "store",
    "shop",
    "seller",
    "vendor",
    "state",
    "city",
    "country",
    "region",
    "type",
    "status",
    "service",
    "plan",
    "segment",
    "length",
    "lenght",
    "count",
    "qty",
    "quantity",
    "flag",
    "param",
}
TIME_WORDS = {"date", "time", "timestamp", "at", "day", "month", "year"}
MAX_CATEGORY = 12
MIN_CATEGORY_ROWS = 20


def person_level(column: str, distinct: int, rows: int) -> bool:
    tokens = split_name(column)
    if tokens & NOT_PERSON_LEVEL or (tokens & TIME_WORDS and not tokens & BIRTH_HINTS):
        return False
    return not (0 < distinct <= MAX_CATEGORY and rows >= MIN_CATEGORY_ROWS)


@dataclass(frozen=True)
class Finding:
    column: str
    kind: str
    reason: str
    normaliser: str


def is_email(v: str) -> bool:
    return bool(EMAIL.match(v))


def is_phone(v: str) -> bool:
    text = PHONE_STRIP.sub("", v)
    return bool(PHONE_VN.match(text) or PHONE_E164.match(text))


def is_citizen_id(v: str) -> bool:
    return len(v) == 12 and v.isdigit() and v[:3] <= "096"


def is_birth_code(v: str) -> bool:
    digits = v.replace("/", "")
    if not digits.isdigit() or len(digits) not in (6, 10):
        return False
    month, day = int(digits[2:4]), int(digits[4:6])
    month = month - 50 if month > 50 else month
    if not (1 <= month <= 12 and 1 <= day <= 31):
        return False
    return len(digits) == 6 or int(digits) % 11 == 0


def is_iban(v: str) -> bool:
    text = v.replace(" ", "").upper()
    if not IBAN.match(text):
        return False
    moved = text[4:] + text[:4]
    return int("".join(str(int(c, 36)) for c in moved)) % 97 == 1


def is_card(v: str) -> bool:
    digits = keep_digits(v)
    return bool(CARD.match(v)) and 13 <= len(digits) <= 19 and passes_luhn(digits)


def passes_luhn(digits: str) -> bool:
    total = 0
    for i, c in enumerate(reversed(digits)):
        d = int(c) * (2 if i % 2 else 1)
        total += d - 9 if d > 9 else d
    return total % 10 == 0


def is_ip(v: str) -> bool:
    try:
        ipaddress.ip_address(v)
    except ValueError:
        return False
    return True


def is_name(v: str) -> bool:
    words = v.split()
    return 1 <= len(words) <= 4 and all(NAME_WORD.match(w) for w in words)


VALUE_CHECKS: list[tuple[str, Callable[[str], bool], str]] = [
    ("email", is_email, "email addresses"),
    ("card_number", is_card, "card numbers with a valid Luhn check"),
    ("account_number", is_iban, "IBANs with a valid mod-97 check"),
    ("phone", is_phone, "phone numbers"),
    ("citizen_id", is_citizen_id, "12-digit citizen ids"),
    ("ip", is_ip, "IP addresses"),
]


def split_name(column: str) -> set[str]:
    return set(column.lower().split("_"))


def share(values: list[str], check: Callable[[str], bool]) -> float:
    return sum(1 for v in values if check(v)) / len(values)


def describe(values: list[str], check: Callable[[str], bool], words: str) -> str:
    return f"{share(values, check):.0%} of {len(values)} sampled values are {words}"


def detect(column: str, raw: list[str], hint: str | None = None) -> Finding | None:
    values = [v.strip() for v in raw[:SAMPLE] if v and v.strip()]
    tokens = split_name(column)
    kind, reason = match_values(values, tokens) if values else ("", "")
    if not kind and (hint or person_level(column, len(set(values)), len(values))):
        kind, reason = match_name(tokens, hint)
    return Finding(column, kind, reason, name_normaliser(kind)) if kind else None


def match_values(values: list[str], tokens: set[str]) -> tuple[str, str]:
    for kind, check, words in VALUE_CHECKS:
        if share(values, check) >= MIN_SHARE:
            return kind, describe(values, check, words)
    if tokens & BIRTH_HINTS and share(values, is_birth_code) >= MIN_SHARE:
        return "birth_code", describe(values, is_birth_code, "birth date codes")
    if looks_like_names(values, tokens):
        return "name", describe(values, is_name, "words like a person's name")
    return "", ""


def looks_like_names(values: list[str], tokens: set[str]) -> bool:
    if not tokens & NAME_HINTS or tokens & NOT_A_PERSON:
        return False
    distinct = len(set(values)) / len(values)
    return distinct >= MIN_NAME_DISTINCT and share(values, is_name) >= MIN_SHARE


def match_name(tokens: set[str], hint: str | None) -> tuple[str, str]:
    if hint:
        return hint, f"the active pack marks this column as {hint}"
    if tokens & BIRTH_HINTS and tokens & {"date", "day"}:
        return "birth_date", "the column name says birth date"
    if tokens & ACCOUNT_HINTS or {"account", "number"} <= tokens:
        return "account_number", "the column name says account number"
    for kind, words in HINTS.items():
        if tokens & words:
            return kind, f"the column name says {kind.replace('_', ' ')}"
    return "", ""


PATTERNS_FILE = "patterns.json"
PATTERNS_ENV = "CEAP_PERSONAL_PATTERNS"
REPO_PATTERNS = (
    Path(__file__).resolve().parents[4] / "services/internal/ingest/personal" / PATTERNS_FILE
)


@dataclass(frozen=True)
class TextMatch:
    kind: str
    start: int
    end: int
    value: str


def find_patterns_file() -> Path:
    for place in (os.environ.get(PATTERNS_ENV, ""), PATTERNS_FILE, str(REPO_PATTERNS)):
        if place and Path(place).is_file():
            return Path(place)
    raise FileNotFoundError(
        f"no personal {PATTERNS_FILE}: set {PATTERNS_ENV} or ship it beside the job"
    )


@cache
def read_patterns() -> dict[str, object]:
    raw: dict[str, object] = json.loads(find_patterns_file().read_text())
    for rule in raw["text"]:  # type: ignore[attr-defined]
        rule["re"] = re.compile(rule["find"], re.ASCII)
    raw["card_groups"] = re.compile(str(raw["cardGroups"]), re.ASCII)
    phone = raw["phone"]
    phone["not_phone"] = [re.compile(n, re.ASCII) for n in phone["notPhone"]]  # type: ignore[index]
    phone["fraction_re"] = re.compile(phone["fraction"], re.ASCII)  # type: ignore[index]
    return raw


def phone_rules() -> dict[str, Any]:
    rules: dict[str, Any] = read_patterns()["phone"]  # type: ignore[assignment]
    return rules


def looks_like_date(value: str) -> bool:
    """A date shape or doubled separators, which no phone has."""
    return any(r.search(value) for r in phone_rules()["not_phone"])


def balanced_brackets(value: str) -> bool:
    opened = value.count("(")
    if opened != value.count(")") or opened > 1:
        return False
    if opened == 0:
        return True
    i, j = value.index("("), value.index(")")
    inner = value[i + 1 : j]
    return i < j and inner != "" and keep_digits(inner) == inner


def is_phone_shape(value: str) -> bool:
    """A phone written in any country's form: + or 00 with an international length, a trunk 0
    with a national length, or 10 to 11 digits in 2 to 5 groups. Date shapes are never phones.
    """
    ph = phone_rules()
    if looks_like_date(value) or not balanced_brackets(value):
        return False
    d = len(keep_digits(value))
    lead = value.lstrip("(")
    for name in ("international", "dialOut"):
        if lead.startswith(ph[name]["prefix"]):
            return bool(ph[name]["minDigits"] <= d <= ph[name]["maxDigits"])
    trunk = ph["trunk"]
    if lead.startswith(trunk["prefix"]):
        if keep_digits(value) == value:
            return bool(trunk["plainMinDigits"] <= d <= trunk["plainMaxDigits"])
        return bool(trunk["minDigits"] <= d <= trunk["maxDigits"])
    return grouped_phone(value, d)


def grouped_phone(value: str, digits: int) -> bool:
    g = phone_rules()["grouped"]
    groups = [x for x in re.split(r"[ .()\-]", value) if x]
    if not g["minDigits"] <= digits <= g["maxDigits"]:
        return False
    if not g["minGroups"] <= len(groups) <= g["maxGroups"]:
        return False
    if groups[0][0] not in g["firstDigits"]:
        return False
    return all(g["minGroupDigits"] <= len(x) <= g["maxGroupDigits"] for x in groups)


def candidate_parts(value: str, n: int) -> list[tuple[int, int]]:
    """The whole value, then less 1..n space-separated groups at the front, then the back."""
    spaces = [i for i, c in enumerate(value) if c == " "]
    parts = [(0, len(value))]
    for k in range(1, min(n, len(spaces)) + 1):
        parts += [(spaces[k - 1] + 1, len(value)), (0, spaces[len(spaces) - k])]
    fraction = phone_rules()["fraction_re"].search(value)
    if fraction:
        parts.append((0, fraction.start()))
    return parts


def keep_number(value: str) -> str:
    plain = keep_digits(value) == value
    card_groups = read_patterns()["card_groups"]
    if (plain or card_groups.match(value)) and is_card(value):  # type: ignore[attr-defined]
        return "card_number"
    if looks_like_date(value):
        return ""
    if is_phone(value):
        return "phone"
    if plain and is_citizen_id(value):
        return "citizen_id"
    if is_phone_shape(value):
        return "phone"
    return ""


def keep_part(rule: dict[str, object], value: str) -> tuple[str, int, int]:
    """The kind and span of the first kept part: the value, or a number less edge groups."""
    parts = candidate_parts(value, int(phone_rules()["dropGroups"]))
    for i, (start, end) in enumerate(parts if rule["check"] == "number" else parts[:1]):
        part = value[start:end]
        if i > 0:
            if not looks_like_date(part) and (is_phone(part) or is_phone_shape(part)):
                return "phone", start, end
            continue
        kind = keep_found(rule, part)
        if kind:
            return kind, start, end
    return "", 0, 0


def keep_found(rule: dict[str, object], value: str) -> str:
    check, kind = str(rule["check"]), str(rule["kind"])
    if check == "iban":
        return kind if is_iban(value) else ""
    if check == "number":
        return keep_number(value)
    return kind


def is_letter(c: str) -> bool:
    return ("a" <= c <= "z") or ("A" <= c <= "Z")


def stands_alone(rule: dict[str, Any], text: str, kind: str, start: int, end: int) -> bool:
    """With a letter on both sides a number is part of an ID such as a hash; with a letter on one
    side ("call07700900123") only a phone with a trunk 0 or a + counts."""
    before = start > 0 and is_letter(text[start - 1])
    after = end < len(text) and is_letter(text[end])
    if rule["check"] != "number" or not (before or after):
        return True
    return not (before and after) and kind == "phone" and text[start] in "0+("


def rule_matches(rule: dict[str, Any], text: str) -> list[tuple[str, int, int]]:
    """Each kept value of one rule. The search resumes right after a found value, on the rest of the
    text, so a value next to another is still found, as Go does."""
    group, out, pos = int(rule["group"]), [], 0
    while pos < len(text):
        m = rule["re"].search(text[pos:])
        if m is None:
            break
        s0, e0 = m.span(group)
        nxt = pos + m.end()
        if s0 >= 0:
            kind, ks, ke = keep_part(rule, text[pos + s0 : pos + e0])
            start, end = pos + s0 + ks, pos + s0 + ke
            if kind and stands_alone(rule, text, kind, start, end):
                out.append((kind, start, end))
            nxt = max(pos + e0, pos + m.start() + 1)
        pos = nxt
    return out


def find_all_in_text(text: str) -> list[TextMatch]:
    found: list[TextMatch] = []
    for rule in read_patterns()["text"]:  # type: ignore[attr-defined]
        for kind, start, end in rule_matches(rule, text):
            if not any(start < f.end and f.start < end for f in found):
                found.append(TextMatch(kind, start, end, text[start:end]))
    return sorted(found, key=lambda f: f.start)


def find_in_text(text: str) -> str:
    for rule in read_patterns()["text"]:  # type: ignore[attr-defined]
        found = rule_matches(rule, text)
        if found:
            return found[0][0]
    return ""


def mask_text(text: str) -> tuple[str, list[TextMatch]]:
    found = find_all_in_text(text)
    mask = str(read_patterns()["mask"])
    out, last = [], 0
    for f in found:
        out += [text[last : f.start], mask.replace("{kind}", f.kind)]
        last = f.end
    out.append(text[last:])
    return "".join(out), found
