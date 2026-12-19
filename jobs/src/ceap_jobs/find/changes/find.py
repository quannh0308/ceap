from dataclasses import dataclass, field
from typing import Any

import pandas as pd

from ceap_jobs.find.changes.points import MAX_MOVE, change_points
from ceap_jobs.find.changes.roles import Dimension, Rate, Roles
from ceap_jobs.find.changes.series import (
    GRAINS,
    MIN_PERIODS,
    Series,
    build_series,
    outside_noise,
    window,
)
from ceap_jobs.find.changes.split import (
    COUNT_TOLERANCE,
    RATE_TOLERANCE,
    Part,
    RateSplit,
    count_parts,
    holds,
    rate_split,
    residual,
)
from ceap_jobs.find.common import Judge

JUDGE = "move"
SHORT = "fewer than {month} full months and {week} full weeks of data".format(**MIN_PERIODS)
Row = dict[str, Any]


@dataclass(frozen=True)
class Frames:
    total: pd.DataFrame
    dimensions: dict[str, pd.DataFrame] = field(default_factory=dict)


@dataclass(frozen=True)
class Found:
    rows: list[Row]
    judge: Judge | None
    skip: str = ""


@dataclass(frozen=True)
class Change:
    series: Series
    lo: int
    at: int
    hi: int

    def row(self, measure: str, before: float, after: float) -> Row:
        return {
            "row_kind": "change",
            "measure": measure,
            "grain": self.series.grain,
            "at": self.series.periods[self.at].date(),
            "before": before,
            "after": after,
        }

    def parts(
        self, kind: str, measure: str, dimension: str, parts: list[Part], check: float
    ) -> list[Row]:
        base = {**self.row(measure, 0.0, 0.0), "row_kind": kind, "dimension": dimension}
        return [
            {
                **base,
                "value": p.value,
                "before": p.before,
                "after": p.after,
                "part": p.part,
                "sum_check": check,
            }
            for p in parts
        ]


def segments(points: list[int], size: int) -> list[tuple[int, int, int]]:
    edges = [0, *points, size]
    return [(edges[k - 1], edges[k], edges[k + 1]) for k in range(1, len(edges) - 1)]


def windows(frame: pd.DataFrame, change: Change) -> tuple[pd.DataFrame, pd.DataFrame]:
    return (
        window(frame, change.series, change.lo, change.at),
        window(frame, change.series, change.at, change.hi),
    )


def rate_wholes(
    rates: tuple[Rate, ...], t0: pd.DataFrame, t1: pd.DataFrame
) -> dict[Rate, RateSplit]:
    out = {}
    for rate in rates:
        if rate.num in t0.columns and rate.den in t0.columns:
            whole = rate_split(t0[rate.num], t0[rate.den], t1[rate.num], t1[rate.den], rate.scale)
            if whole is not None:
                out[rate] = whole
    return out


def count_rows(
    change: Change, measure: str, dim: Dimension, b: pd.DataFrame, a: pd.DataFrame, total: float
) -> list[Row]:
    parts = count_parts(b["rows"], a["rows"])
    if not holds(parts, total, COUNT_TOLERANCE):
        return []
    return change.parts("count_part", measure, dim.name, parts, residual(parts, total))


def rate_rows(
    change: Change, dim: Dimension, b: pd.DataFrame, a: pd.DataFrame, wholes: dict[Rate, RateSplit]
) -> list[Row]:
    rows: list[Row] = []
    for rate, whole in wholes.items():
        split = rate_split(b[rate.num], b[rate.den], a[rate.num], a[rate.den], rate.scale)
        if split is None:
            continue
        both = split.mix + split.rate
        delta = whole.after - whole.before
        if holds(both, delta, RATE_TOLERANCE):
            check = residual(both, delta)
            rows += change.parts("mix", rate.name, dim.name, split.mix, check)
            rows += change.parts("rate", rate.name, dim.name, split.rate, check)
    return rows


def split_change(change: Change, roles: Roles, frames: Frames) -> list[Row]:
    t0, t1 = windows(frames.total, change)
    before, after = float(t0["rows"].sum()), float(t1["rows"].sum())
    rows = [change.row(roles.measure, before, after)]
    if not outside_noise(change.series, change.lo, change.at, change.hi):
        return rows
    wholes = rate_wholes(roles.rates, t0, t1)
    rows += [change.row(r.name, w.before, w.after) for r, w in wholes.items()]
    for dim in roles.dimensions:
        frame = frames.dimensions.get(dim.name)
        if frame is None or frame.empty:
            continue
        b, a = windows(frame, change)
        rows += count_rows(change, roles.measure, dim, b, a, after - before)
        if dim.rates:
            rows += rate_rows(change, dim, b, a, wholes)
    return rows


def run_judge(moves: list[int]) -> Judge:
    kept = [m for m in moves if m <= MAX_MOVE]
    value = max(kept, default=0)
    return Judge.at_most(JUDGE, float(value), float(MAX_MOVE))


def find_changes(frames: Frames, roles: Roles) -> Found:
    series = [build_series(frames.total, g) for g in GRAINS]
    series = [s for s in series if len(s.periods) >= MIN_PERIODS[s.grain]]
    if not series:
        return Found([], None, SHORT)
    rows: list[Row] = []
    moves: list[int] = []
    for one in series:
        points = change_points(one.values)
        moves += [m for _, m in points]
        stable = [at for at, m in points if m <= MAX_MOVE]
        for lo, at, hi in segments(stable, len(one.periods)):
            rows += split_change(Change(one, lo, at, hi), roles, frames)
    return Found(rows, run_judge(moves))
