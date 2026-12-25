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
def read_patterns() -> dict[str, Any]:
    raw: dict[str, Any] = json.loads(find_patterns_file().read_text())
    for rule in raw["text"]:
        rule["re"] = re.compile(rule["find"], re.ASCII)
    raw["card_groups"] = re.compile(str(raw["cardGroups"]), re.ASCII)
    ph = raw["phone"]
    ph["not_phone"] = [re.compile(n, re.ASCII) for n in ph["notPhone"]]
    for name in ("decimal", "ip", "thousands", "years", "fraction"):
        ph[name + "_re"] = re.compile(ph[name], re.ASCII)
    return raw


def phone_rules() -> dict[str, Any]:
    rules: dict[str, Any] = read_patterns()["phone"]
    return rules


@dataclass(frozen=True)
class Context:
    """What the text around a number says: a phone word or an ID word just before it, and whether it
    sits inside an ID token or touches letters."""

    phone_word: bool = False
    id_word: bool = False
    id_token: bool = False
    letter_before: bool = False
    letter_after: bool = False


def is_letter(c: str) -> bool:
    return c.isalpha()


def has_word(text: str, word: str) -> bool:
    i = text.find(word)
    while i >= 0:
        before = text[i - 1] if i > 0 else " "
        after = text[i + len(word)] if i + len(word) < len(text) else " "
        if not ("a" <= before <= "z") and not ("a" <= after <= "z"):
            return True
        i = text.find(word, i + 1)
    return False


def last_word(text: str) -> str:
    m = re.search(r"([^\W\d_]+)[^\w]{0,3}$", text)
    return m.group(1) if m else ""


def token_around(text: str, start: int, end: int) -> str:
    i, j = start, end
    while i > 0 and (text[i - 1].isalnum() or text[i - 1] == "-"):
        i -= 1
    while j < len(text) and (text[j].isalnum() or text[j] == "-"):
        j += 1
    return text[i:j]


def is_id_token(token: str) -> bool:
    """A hex hash or UUID, or a token that switches between letters and digits 3 or more times."""
    rule = phone_rules()["idToken"]
    hex_letters = sum(1 for c in token if c in "abcdefABCDEF")
    long_hex = len(token) >= rule["minLength"] and hex_letters >= rule["minHexLetters"]
    if long_hex and all(c in "0123456789abcdefABCDEF-" for c in token):
        return True
    kinds = ["d" if c.isdigit() else "l" for c in token if c.isalnum()]
    switches = sum(1 for a, b in zip(kinds, kinds[1:], strict=False) if a != b)
    return bool(switches >= rule["minSwitches"])


def read_context(text: str, start: int, end: int, cue_at: int) -> Context:
    """Cue words are read before the whole run (cue_at), so a part of it keeps the run's cue."""
    ph = phone_rules()
    before = text[max(0, cue_at - int(ph["cueWindow"])) : cue_at].lower()
    phone_word = any(has_word(before, w) for w in ph["phoneWords"])
    word = last_word(before)
    return Context(
        phone_word=phone_word,
        id_word=not phone_word and (word in ph["idWords"] or before.rstrip(" ").endswith("#")),
        id_token=is_id_token(token_around(text, start, end)),
        letter_before=start > 0 and is_letter(text[start - 1]),
        letter_after=end < len(text) and is_letter(text[end]),
    )


def looks_like_date(value: str) -> bool:
    """A date with a 4-digit year or doubled separators, which no phone has."""
    return any(r.search(value) for r in phone_rules()["not_phone"])


def never_phone(value: str) -> bool:
    """Dates, decimals, IP addresses and year lists are never phones."""
    ph = phone_rules()
    plain_shapes = (ph["decimal_re"], ph["ip_re"], ph["years_re"])
    return looks_like_date(value) or any(r.match(value) for r in plain_shapes)


def balanced_brackets(value: str) -> bool:
    opened = value.count("(")
    if opened != value.count(")") or opened > 1:
        return False
    if opened == 0:
        return True
    i, j = value.index("("), value.index(")")
    inner = value[i + 1 : j].lstrip("+")
    return i < j and inner != "" and keep_digits(inner) == inner


def within(digits: int, rule: dict[str, Any]) -> bool:
    return bool(rule["minDigits"] <= digits <= rule["maxDigits"])


MIN_PLAIN_CARD_DIGITS = 15


def plus_led(value: str) -> bool:
    """A number that starts with + or a dial-out code and a separator, which no ID does, so an ID
    word before it does not rule it out."""
    lead = value.lstrip("(")
    return lead.startswith("+") or (dial_out_prefix(lead) and keep_digits(value) != value)


def refused_by_context(value: str, ctx: Context) -> bool:
    """An ID word or token, a never-phone shape, or letters around a number that is not a phone."""
    id_word = ctx.id_word and not plus_led(value)
    if id_word or ctx.id_token or never_phone(value) or not balanced_brackets(value):
        return True
    if ctx.letter_before and ctx.letter_after and not ctx.phone_word:
        return True
    plain = keep_digits(value) == value
    touching = ctx.letter_before or ctx.letter_after
    return plain and touching and not ctx.phone_word and not value.lstrip("(").startswith("0")


def is_phone_shape(value: str, ctx: Context = Context()) -> bool:
    """A phone by how it is written, in any country; see patterns.json about."""
    ph = phone_rules()
    if refused_by_context(value, ctx):
        return False
    d = len(keep_digits(value))
    lead = value.lstrip("(")
    plain = keep_digits(value) == value
    if lead.startswith(ph["international"]["prefix"]):
        return within(d, ph["international"])
    if dial_out_prefix(lead) and not plain:
        return within(d, ph["dialOut"])
    if ctx.phone_word:
        return within(d, ph["cued"])
    if ph["thousands_re"].match(value):
        return False
    return national_phone(value, lead, plain, d)


def dial_out_prefix(lead: str) -> bool:
    """Whether a number starts with an international prefix: + or a dial-out code."""
    ph = phone_rules()
    prefixes = [ph["international"]["prefix"], *ph["dialOut"]["prefixes"]]
    return any(lead.startswith(p) for p in prefixes)


def national_phone(value: str, lead: str, plain: bool, d: int) -> bool:
    """A dial-out code or a trunk 0 with its length, else a plain or grouped number."""
    ph = phone_rules()
    if dial_out_prefix(lead):
        return not plain and within(d, ph["dialOut"])
    trunk = ph["trunk"]
    if lead.startswith(trunk["prefix"]):
        if plain:
            return bool(trunk["plainMinDigits"] <= d <= trunk["plainMaxDigits"])
        return within(d, trunk)
    if plain:
        return plain_phone(value, d)
    return grouped_phone(value, d)


def plain_phone(value: str, digits: int) -> bool:
    p = phone_rules()["plain"]
    if not p["minDigits"] <= digits <= p["maxDigits"]:
        return False
    return digits > p["shortMaxDigits"] or value[0] in p["shortFirstDigits"]


def grouped_phone(value: str, digits: int) -> bool:
    g = phone_rules()["grouped"]
    groups = [x for x in re.split(r"[ ./()\-]", value) if x]
    if not g["minDigits"] <= digits <= g["maxDigits"]:
        return False
    if not g["minGroups"] <= len(groups) <= g["maxGroups"]:
        return False
    if len(groups[0]) == 1 and digits != g["oneDigitLeadDigits"]:
        return False
    return all(g["minGroupDigits"] <= len(x) <= g["maxGroupDigits"] for x in groups)


def candidate_parts(value: str, n: int) -> list[tuple[int, int]]:
    """The whole value, then less 1..n groups (split at spaces and slashes) at the back, then the
    front, then without a trailing 1-2 digit fraction."""
    spaces = [i for i, c in enumerate(value) if c in " /"]
    parts = [(0, len(value))]
    for k in range(1, min(n, len(spaces)) + 1):
        parts += [(0, spaces[len(spaces) - k]), (spaces[k - 1] + 1, len(value))]
    fraction = phone_rules()["fraction_re"].search(value)
    if fraction:
        parts.append((0, fraction.start()))
    return parts


def keep_number(value: str, ctx: Context) -> str:
    plain = keep_digits(value) == value
    card_groups = read_patterns()["card_groups"]
    touching = ctx.letter_before or ctx.letter_after
    if ctx.id_token:
        return ""
    if not touching and card_groups.match(value) and is_card(value):
        return "card_number"
    if not touching and plain and is_card(value) and len(value) >= MIN_PLAIN_CARD_DIGITS:
        return "card_number"
    if never_phone(value):
        return ""
    if not touching and plain and is_citizen_id(value):
        return "citizen_id"
    if is_phone_shape(value, ctx):
        return "phone"
    return ""


def matching_close(w: str) -> int:
    """The index of the bracket that closes the one at w[0], or -1."""
    depth = 0
    for k, c in enumerate(w):
        if c == "(":
            depth += 1
        elif c == ")":
            depth -= 1
            if depth == 0:
                return k
    return -1


def trim_brackets(value: str) -> tuple[int, int]:
    """Trims a bracket pair around the whole run and an unmatched bracket at either end, so
    "((21) 3456-7890)" and "(tel. (030) 1234 5678)" are judged on the number alone."""
    i, j = 0, len(value)
    while i < j:
        w = value[i:j]
        opens, closes = w.count("("), w.count(")")
        if w[0] == "(" and w[-1] == ")" and matching_close(w) == len(w) - 1:
            i, j = i + 1, j - 1
        elif w[0] == "(" and opens > closes:
            i += 1
        elif w[-1] == ")" and closes > opens:
            j -= 1
        else:
            break
    return i, j


def keep_part(rule: dict[str, Any], text: str, s0: int, e0: int) -> tuple[str, int, int]:
    """The kind and span of the first kept part: the value, or a phone less its edge groups."""
    value = text[s0:e0]
    if rule["check"] != "number":
        return keep_found(rule, value), s0, e0
    ts, te = trim_brackets(value)
    value, s0 = value[ts:te], s0 + ts
    card_shape = read_patterns()["card_groups"].match(value) is not None
    international = dial_out_prefix(value.lstrip("("))
    for i, (ps, pe) in enumerate(candidate_parts(value, int(phone_rules()["dropGroups"]))):
        if i > 0 and card_shape:
            break
        if i > 0 and international:
            continue
        part = value[ps:pe]
        ctx = read_context(text, s0 + ps, s0 + pe, s0)
        if i > 0 and is_phone_shape(part, ctx):
            return "phone", s0 + ps, s0 + pe
        kind = keep_number(part, ctx) if i == 0 else ""
        if kind:
            return kind, s0 + ps, s0 + pe
    return "", 0, 0


def keep_found(rule: dict[str, Any], value: str) -> str:
    check, kind = str(rule["check"]), str(rule["kind"])
    if check == "iban":
        return kind if is_iban(value) else ""
    return kind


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
            kind, start, end = keep_part(rule, text, pos + s0, pos + e0)
            nxt = max(pos + e0, pos + m.start() + 1)
            if kind:
                out.append((kind, start, end))
                nxt = end
        pos = nxt
    return out


def find_all_in_text(text: str) -> list[TextMatch]:
    found: list[TextMatch] = []
    for rule in read_patterns()["text"]:
        for kind, start, end in rule_matches(rule, text):
            if not any(start < f.end and f.start < end for f in found):
                found.append(TextMatch(kind, start, end, text[start:end]))
    return sorted(found, key=lambda f: f.start)


def find_in_text(text: str) -> str:
    for rule in read_patterns()["text"]:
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
