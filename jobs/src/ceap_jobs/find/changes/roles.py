from dataclasses import dataclass

from ceap_jobs.cube.plan import Plan

MEASURES = {
    "trip": "rides",
    "transaction": "transactions",
    "log": "lines",
    "measurement": "readings",
}
SHAPE_GRAINS = {
    "trip": ("place_day", "place_hour_day", "hour_day", "place_band"),
    "transaction": ("type", "band", "total"),
    "log": ("hour_level", "template"),
}
TOTAL_GRAINS = {
    "trip": ("day", "place_day", "place_hour_day"),
    "transaction": ("day", "base"),
    "log": ("hour_level", "base"),
    "measurement": ("base",),
}
DURATIONS = (("_duration", 3600.0), ("duration_seconds", 3600.0), ("duration_minutes", 60.0))
SUM_PREFIX = "s:"


@dataclass(frozen=True)
class Rate:
    name: str
    num: str
    den: str
    scale: float


@dataclass(frozen=True)
class Dimension:
    name: str
    grain: str
    column: str
    rates: bool = True


@dataclass(frozen=True)
class Roles:
    shape: str
    measure: str
    total_grain: str
    dimensions: tuple[Dimension, ...]
    rates: tuple[Rate, ...]

    def sum_keys(self) -> tuple[str, ...]:
        names = [x for r in self.rates for x in (r.num, r.den) if x.startswith(SUM_PREFIX)]
        return tuple(dict.fromkeys(n[len(SUM_PREFIX) :] for n in names))


def shape_of(grains: set[str], plan: Plan | None) -> str:
    if plan is not None:
        return plan.shape
    for shape, names in SHAPE_GRAINS.items():
        if grains & set(names):
            return shape
    return "snapshot"


def first(names: tuple[str, ...], have: set[str]) -> str:
    return next((n for n in names if n in have), "")


def key_like(keys: set[str], role: str, words: tuple[str, ...]) -> str:
    if role:
        return role if role in keys else ""
    return next((k for w in words for k in sorted(keys) if w in k.lower()), "")


def trip_dimensions(grains: set[str], total: str) -> list[Dimension]:
    out = []
    place = first(("place_day", "place_hour_day"), grains)
    if place:
        out.append(Dimension("place", place, "place"))
        band = "extra" if place == "place_day" else "hour_band"
        out.append(Dimension("hour_band", place, band))
    out.append(Dimension("day_type", total, "day_type"))
    out.append(Dimension("payment", total, "payment", rates=False))
    return out


def trip_rates(keys: set[str], plan: Plan | None) -> list[Rate]:
    distance = key_like(keys, plan.distance if plan else "", ("distance",))
    amount = key_like(keys, plan.amount if plan else "", ("fare", "amount"))
    duration = next(((k, s) for k, s in DURATIONS if k in keys), None)
    out = []
    if distance and duration:
        out.append(Rate("speed", SUM_PREFIX + distance, SUM_PREFIX + duration[0], duration[1]))
    if distance and amount:
        out.append(Rate("fare_per_mile", SUM_PREFIX + amount, SUM_PREFIX + distance, 1.0))
    return out


def transaction_roles(
    grains: set[str], keys: set[str], plan: Plan | None
) -> tuple[list[Dimension], list[Rate]]:
    dims = []
    if "base" in grains:
        dims.append(Dimension((plan.type if plan else "") or "type", "base", "kind"))
        dims.append(Dimension("amount_band", "base", "band"))
    rates = [Rate("outcome_share", "outcome", "rows", 1.0)]
    amount = key_like(keys, plan.amount if plan else "", ("amount",))
    if amount:
        rates.append(Rate("average_amount", SUM_PREFIX + amount, "clean_rows", 1.0))
    return dims, rates


def log_dimensions(grains: set[str], plan: Plan | None) -> list[Dimension]:
    dims = []
    if "hour_level" in grains:
        dims.append(Dimension((plan.level if plan else "") or "level", "hour_level", "kind"))
    if "base" in grains:
        dims.append(Dimension((plan.source if plan else "") or "source", "base", "extra"))
    return dims


def roles_of(grains: set[str], keys: set[str], plan: Plan | None) -> Roles | None:
    shape = shape_of(grains, plan)
    total = first(TOTAL_GRAINS.get(shape, ()), grains)
    if not total:
        return None
    dims: list[Dimension] = []
    rates: list[Rate] = []
    if shape == "trip":
        dims, rates = trip_dimensions(grains, total), trip_rates(keys, plan)
    elif shape == "transaction":
        dims, rates = transaction_roles(grains, keys, plan)
    elif shape == "measurement":
        dims = [Dimension((plan.type if plan else "") or "element", total, "kind", rates=False)]
    else:
        dims = log_dimensions(grains, plan)
    return Roles(shape, MEASURES[shape], total, tuple(dims), tuple(rates))
