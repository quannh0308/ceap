import re
from dataclasses import dataclass, field
from typing import Any

from ceap_jobs.names import check_dataset_id

SHAPES = ("trip", "snapshot", "transaction", "log", "measurement")
TIME_KINDS = ("calendar", "index", "day_number")
KINDS = ("error", "reversal", "drop", "refund")
OPS = ("<", ">", "<=", ">=")
DERIVED = ("_duration", "_speed", "_fpm", "_tenure")
COLUMN = re.compile(r"^[A-Za-z_][A-Za-z0-9_ ]{0,127}$")
RULE_NAME = re.compile(r"^[A-Za-z0-9 ,.%()/-]{3,80}$")
VALUE = re.compile(r"^[A-Za-z0-9 _.-]{1,40}$")


@dataclass(frozen=True)
class Rule:
    name: str
    kind: str
    column: str
    op: str
    value: float
    unless_column: str = ""
    unless_values: tuple[str, ...] = ()


@dataclass(frozen=True)
class TimeLink:
    dataset: str
    version: int
    key: str
    column: str


@dataclass(frozen=True)
class Plan:
    dataset: str
    version: int
    rows: int
    shape: str
    time: str = ""
    end: str = ""
    time_kind: str = "calendar"
    place: str = ""
    type: str = ""
    amount: str = ""
    distance: str = ""
    level: str = ""
    source: str = ""
    template: str = ""
    tenure: str = ""
    tenure_from: str = ""
    tenure_to: str = ""
    outcome: str = ""
    outcome_value: str = ""
    card: str = ""
    card_value: str = ""
    cash_value: str = ""
    partition: str = ""
    measures: tuple[str, ...] = ()
    empty: tuple[str, ...] = ()
    by_value: tuple[str, ...] = ()
    segments: tuple[str, ...] = ()
    when: tuple[str, ...] = ()
    positive: tuple[str, ...] = ()
    rules: tuple[Rule, ...] = field(default_factory=tuple)
    time_from: TimeLink | None = None

    def columns(self) -> list[str]:
        singles = [self.time, self.end, self.place, self.type, self.amount, self.distance]
        singles += [self.level, self.source, self.template, self.tenure, self.outcome, self.card]
        singles += [self.tenure_from, self.tenure_to]
        many = [
            *self.measures,
            *self.empty,
            *self.by_value,
            *self.segments,
            *self.when,
            *self.positive,
        ]
        rules = [r.column for r in self.rules] + [r.unless_column for r in self.rules]
        names = [c for c in [*singles, *many, *rules, self.partition] if c and c not in DERIVED]
        return list(dict.fromkeys(names))


def check_column(name: str) -> str:
    if name and name not in DERIVED and not COLUMN.match(name):
        raise ValueError(f"column {name!r} in the cube plan is not a column name")
    return name


def read_rule(raw: dict[str, Any]) -> Rule:
    name, kind, op = str(raw["name"]), str(raw["kind"]), str(raw["op"])
    if not RULE_NAME.match(name) or kind not in KINDS or op not in OPS:
        raise ValueError(f"rule {name!r} in the cube plan is not a rule")
    values = tuple(str(v) for v in raw.get("unlessValues", []))
    if not all(VALUE.match(v) for v in values):
        raise ValueError(f"rule {name!r} has a value that is not a code")
    column, unless = check_column(str(raw["column"])), check_column(str(raw.get("unless", "")))
    return Rule(name, kind, column, op, float(raw["value"]), unless, values)


TEXT_FIELDS: tuple[str, ...] = ("time", "end", "place", "type", "amount", "distance", "level")
TEXT_FIELDS += ("source", "template", "tenure", "outcome", "card", "partition")
LIST_FIELDS = {"measures": "measures", "empty": "empty", "byValue": "by_value"}
LIST_FIELDS |= {"segments": "segments", "when": "when", "positive": "positive"}


def read_time_link(raw: dict[str, Any] | None) -> TimeLink | None:
    if not raw:
        return None
    return TimeLink(
        dataset=check_dataset_id(str(raw["dataset"])),
        version=int(raw["version"]),
        key=check_column(str(raw["key"])),
        column=check_column(str(raw["column"])),
    )


def read_plan(raw: dict[str, Any]) -> Plan:
    shape = str(raw["shape"])
    if shape not in SHAPES:
        raise ValueError(f"shape {shape!r} is not a cube shape")
    texts = {k: check_column(str(raw.get(k, ""))) for k in TEXT_FIELDS}
    lists = {v: tuple(check_column(str(c)) for c in raw.get(k, [])) for k, v in LIST_FIELDS.items()}
    codes = {k: str(raw.get(k, "")) for k in ("outcomeValue", "cardValue", "cashValue")}
    if not all(VALUE.match(v) for v in codes.values() if v):
        raise ValueError("a code in the cube plan is not a code")
    kind = str(raw.get("timeKind", "calendar"))
    if kind not in TIME_KINDS:
        raise ValueError(f"time kind {kind!r} is not one of {', '.join(TIME_KINDS)}")
    fields: dict[str, Any] = {**texts, **lists}
    fields["time_from"] = read_time_link(raw.get("timeFrom"))
    fields["tenure_from"] = check_column(str(raw.get("tenureFrom", "")))
    fields["tenure_to"] = check_column(str(raw.get("tenureTo", "")))
    return Plan(
        dataset=check_dataset_id(str(raw["dataset"])),
        version=int(raw["version"]),
        rows=int(raw["rows"]),
        shape=shape,
        time_kind=kind,
        outcome_value=codes["outcomeValue"],
        card_value=codes["cardValue"],
        cash_value=codes["cashValue"],
        rules=tuple(read_rule(r) for r in raw.get("rules", [])),
        **fields,
    )
