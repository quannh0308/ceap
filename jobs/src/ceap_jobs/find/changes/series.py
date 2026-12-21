from dataclasses import dataclass

import numpy as np
import pandas as pd
from numpy.typing import NDArray

GRAINS = ("month", "week")
MIN_PERIODS = {"month": 5, "week": 8}
YEAR_LAG = {"month": pd.DateOffset(months=12), "week": pd.DateOffset(weeks=52)}
PRE_PERIODS = {"month": 12, "week": 52}
POST_PERIODS = {"month": 4, "week": 17}
MIN_PRE = {"month": 6, "week": 26}
MAX_PERIODS = {"month": 120, "week": 260}


@dataclass(frozen=True)
class Series:
    grain: str
    periods: list[pd.Timestamp]
    days: NDArray[np.float64]
    values: NDArray[np.float64]


def period_of(days: "pd.Series[pd.Timestamp]", grain: str) -> "pd.Series[pd.Timestamp]":
    if grain == "month":
        return days.dt.to_period("M").dt.start_time
    return (days - pd.to_timedelta(days.dt.weekday, unit="D")).dt.normalize()


def expected_days(period: pd.Timestamp, grain: str) -> int:
    return int(period.days_in_month) if grain == "month" else 7


def with_period(cells: pd.DataFrame, grain: str) -> pd.DataFrame:
    return cells.assign(period=period_of(cells["day"], grain))


def build_series(total: pd.DataFrame, grain: str) -> Series:
    cells = with_period(total, grain)
    by = cells.groupby("period").agg(rows=("rows", "sum"), days=("day", "nunique")).sort_index()
    stamps = [pd.Timestamp(str(p)) for p in by.index]
    full = [expected_days(p, grain) == n for p, n in zip(stamps, by["days"], strict=True)]
    by = by[full].iloc[-MAX_PERIODS[grain] :]
    days = by["days"].to_numpy(dtype=float)
    values = by["rows"].to_numpy(dtype=float) / np.maximum(days, 1)
    return Series(grain, [pd.Timestamp(p) for p in by.index], days, values)


def window(cells: pd.DataFrame, series: Series, lo: int, hi: int) -> pd.DataFrame:
    chosen = with_period(cells, series.grain)
    chosen = chosen[chosen["period"].isin(series.periods[lo:hi])]
    numbers = chosen.drop(columns=["day", "period"]).groupby("value").sum()
    return numbers / float(series.days[lo:hi].sum())


def year_earlier(series: Series, i: int) -> float | None:
    earlier = series.periods[i] - YEAR_LAG[series.grain]
    if earlier not in series.periods:
        return None
    then = float(series.values[series.periods.index(earlier)])
    return then if then > 0 else None


def year_on_year(series: Series, i: int) -> float | None:
    then = year_earlier(series, i)
    return float(series.values[i]) / then - 1 if then else None


def seasonal_band(series: Series, at: int) -> tuple[float, float, float] | None:
    lo = max(0, at - PRE_PERIODS[series.grain])
    pre = [d for d in (year_on_year(series, i) for i in range(lo, at)) if d is not None]
    hi = min(len(series.periods), at + POST_PERIODS[series.grain])
    pairs = [(float(series.values[i]), year_earlier(series, i)) for i in range(at, hi)]
    now = sum(v for v, then in pairs if then)
    then = sum(t for _, t in pairs if t)
    if len(pre) < MIN_PRE[series.grain] or then <= 0:
        return None
    return min(pre), max(pre), now / then - 1


def spread_band(series: Series, lo: int, at: int, hi: int) -> tuple[float, float, float]:
    before = series.values[lo:at]
    mean = float(before.mean())
    deviations = before / mean - 1 if mean > 0 else np.zeros_like(before)
    change = float(series.values[at:hi].mean() / mean - 1) if mean > 0 else 0.0
    return float(deviations.min()), float(deviations.max()), change


def outside_noise(series: Series, lo: int, at: int, hi: int) -> bool:
    band = seasonal_band(series, at) or spread_band(series, lo, at, hi)
    low, high, change = band
    return change < low or change > high
