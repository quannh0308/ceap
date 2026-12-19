from dataclasses import dataclass

import pandas as pd

COUNT_TOLERANCE = 0.5
RATE_TOLERANCE = 0.01


@dataclass(frozen=True)
class Part:
    value: str
    before: float
    after: float
    part: float


@dataclass(frozen=True)
class RateSplit:
    before: float
    after: float
    mix: list[Part]
    rate: list[Part]


def aligned(
    before: "pd.Series[float]", after: "pd.Series[float]"
) -> tuple["pd.Series[float]", "pd.Series[float]"]:
    index = before.index.union(after.index)
    return before.reindex(index, fill_value=0.0), after.reindex(index, fill_value=0.0)


def count_parts(before: "pd.Series[float]", after: "pd.Series[float]") -> list[Part]:
    b, a = aligned(before, after)
    return [Part(str(v), float(b[v]), float(a[v]), float(a[v] - b[v])) for v in b.index]


def value_rates(
    num: "pd.Series[float]", den: "pd.Series[float]", scale: float
) -> "pd.Series[float]":
    return scale * num / den.where(den > 0)


def rate_split(
    num0: "pd.Series[float]",
    den0: "pd.Series[float]",
    num1: "pd.Series[float]",
    den1: "pd.Series[float]",
    scale: float,
) -> RateSplit | None:
    n0, n1 = aligned(num0, num1)
    d0, d1 = aligned(den0.reindex(n0.index, fill_value=0.0), den1.reindex(n1.index, fill_value=0.0))
    n0, n1 = n0.where(d0 > 0, 0.0), n1.where(d1 > 0, 0.0)
    total0, total1 = float(d0.sum()), float(d1.sum())
    if total0 <= 0 or total1 <= 0:
        return None
    w0, w1 = d0 / total0, d1 / total1
    r0, r1 = value_rates(n0, d0, scale), value_rates(n1, d1, scale)
    r0, r1 = r0.fillna(r1).fillna(0.0), r1.fillna(r0).fillna(0.0)
    mix = (w1 - w0) * (r0 + r1) / 2
    rate = (r1 - r0) * (w0 + w1) / 2
    return RateSplit(
        before=scale * float(n0.sum()) / total0,
        after=scale * float(n1.sum()) / total1,
        mix=[Part(str(v), float(w0[v]), float(w1[v]), float(mix[v])) for v in mix.index],
        rate=[Part(str(v), float(r0[v]), float(r1[v]), float(rate[v])) for v in rate.index],
    )


def residual(parts: list[Part], total: float) -> float:
    return sum(p.part for p in parts) - total


def holds(parts: list[Part], total: float, tolerance: float) -> bool:
    return abs(residual(parts, total)) <= tolerance
