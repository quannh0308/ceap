"""The profile plan: which entity a dataset is profiled by, and the columns each measure reads.

PickFinders builds it from the shape and the roles of milestone 44b and passes it as `--plan`.
Zones and templates are read from the cube; cards and customers from the table, because the cube
keeps no key. A label column never becomes a measure: a plan that names one is refused.
"""

import re
from dataclasses import dataclass, field
from typing import Any

from ceap_jobs.cube.plan import check_column
from ceap_jobs.names import check_dataset_id

KINDS = {"zone": "trip", "template": "log", "card": "transaction", "customer": "snapshot"}
NOUNS = ("zone", "template", "card", "account", "sender", "customer")
FROM_CUBE = ("zone", "template")
CODE = re.compile(r"^[A-Za-z0-9 _.-]{1,40}$")
MEASURE = re.compile(r"^[a-z][a-z0-9_]{0,40}$")
PER = ("week", "total")


@dataclass(frozen=True)
class Lookup:
    dataset: str
    on: str
    column: str
    measure: str


@dataclass(frozen=True)
class Join:
    dataset: str
    key: str
    measure: str
    per: str = "total"
    time: str = ""


@dataclass(frozen=True)
class ProfilePlan:
    kind: str
    key: str = ""
    noun: str = ""
    time: str = ""
    amount: str = ""
    distance: str = ""
    code: str = ""
    flag: str = ""
    flag_value: str = ""
    flag_name: str = ""
    since: str = ""
    measures: tuple[str, ...] = ()
    services: tuple[str, ...] = ()
    labels: tuple[str, ...] = ()
    lookups: tuple[Lookup, ...] = field(default_factory=tuple)
    joins: tuple[Join, ...] = field(default_factory=tuple)

    @property
    def from_cube(self) -> bool:
        return self.kind in FROM_CUBE

    def columns(self) -> list[str]:
        singles = [self.key, self.time, self.amount, self.code, self.flag, self.since]
        names = [*singles, *self.measures, *self.services, *[x.on for x in self.lookups]]
        return list(dict.fromkeys(n for n in names if n))


def measure_name(name: str) -> str:
    if not MEASURE.match(name):
        raise ValueError(f"measure {name!r} in the profile plan is not a measure name")
    return name


def read_lookup(raw: dict[str, Any]) -> Lookup:
    return Lookup(
        dataset=check_dataset_id(str(raw["dataset"])),
        on=check_column(str(raw["on"])),
        column=check_column(str(raw["column"])),
        measure=measure_name(str(raw["measure"])),
    )


def read_join(raw: dict[str, Any]) -> Join:
    per = str(raw.get("per", "total"))
    time = check_column(str(raw.get("time", "")))
    if per not in PER or (per == "week" and not time):
        raise ValueError(f"join per {per!r} needs a time column and is week or total")
    return Join(
        dataset=check_dataset_id(str(raw["dataset"])),
        key=check_column(str(raw["key"])),
        measure=measure_name(str(raw["measure"])),
        per=per,
        time=time,
    )


TEXTS = {"key": "key", "time": "time", "amount": "amount", "distance": "distance"}
TEXTS |= {"code": "code", "flag": "flag", "since": "since"}
LISTS = {"measures": "measures", "services": "services", "labels": "labels"}


def refuse_labels(plan: ProfilePlan) -> ProfilePlan:
    read = set(plan.columns()) | {x.column for x in plan.lookups} | {plan.distance}
    named = {x.measure for x in plan.lookups} | {x.measure for x in plan.joins}
    hit = sorted((read | named) & set(plan.labels))
    if hit:
        raise ValueError(f"label column {hit[0]!r} may not be a profile measure")
    return plan


def read_profile_plan(raw: dict[str, Any]) -> ProfilePlan:
    kind = str(raw["kind"])
    if kind not in KINDS:
        raise ValueError(f"kind {kind!r} is not a profile kind")
    texts = {v: check_column(str(raw.get(k, ""))) for k, v in TEXTS.items()}
    lists = {v: tuple(check_column(str(c)) for c in raw.get(k, [])) for k, v in LISTS.items()}
    flag_value, flag_name = str(raw.get("flagValue", "")), str(raw.get("flagName", "flag"))
    if flag_value and not CODE.match(flag_value):
        raise ValueError("the flag value in the profile plan is not a code")
    if kind not in FROM_CUBE and not texts["key"]:
        raise ValueError(f"a {kind} profile needs a key column")
    noun = str(raw.get("noun", "")) or kind
    if noun not in NOUNS:
        raise ValueError(f"noun {noun!r} is not an entity noun")
    fields: dict[str, Any] = {**texts, **lists}
    plan = ProfilePlan(
        kind=kind,
        noun=noun,
        flag_value=flag_value,
        flag_name=measure_name(flag_name),
        lookups=tuple(read_lookup(x) for x in raw.get("lookups", [])),
        joins=tuple(read_join(x) for x in raw.get("joins", [])),
        **fields,
    )
    return refuse_labels(plan)
