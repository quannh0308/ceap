from dataclasses import dataclass
from datetime import date, datetime, timedelta

import numpy as np
import pandas as pd
from numpy.typing import NDArray

Values = NDArray[np.float64]


@dataclass(frozen=True)
class Grain:
    per_day: int
    measures: tuple[str, ...]
    peaks: bool
    total: bool


GRAINS: dict[str, Grain] = {
    "place_hour_day": Grain(24, ("rides", "speed"), peaks=True, total=False),
    "hour_level": Grain(24, ("lines",), peaks=False, total=True),
    "day": Grain(1, ("count", "amount"), peaks=False, total=False),
    "element_day": Grain(1, ("value",), peaks=False, total=False),
}
ALL = "all"


@dataclass(frozen=True)
class Panel:
    grain: str
    per_day: int
    start: date
    series: tuple[str, ...]
    values: dict[str, Values]

    @property
    def steps(self) -> int:
        return next(iter(self.values.values())).shape[1]

    @property
    def weeks(self) -> float:
        return self.steps / (7 * self.per_day)

    def time(self, step: int) -> datetime:
        return datetime(self.start.year, self.start.month, self.start.day) + timedelta(
            hours=step * 24 // self.per_day
        )


def pick_grain(grains: set[str]) -> str | None:
    return next((g for g in GRAINS if g in grains), None)


def is_calendar_day(text: str) -> bool:
    try:
        date.fromisoformat(text)
    except ValueError:
        return False
    return True


def grid(cells: pd.DataFrame, column: str, start: date, steps: int, per_day: int) -> Values:
    names = sorted(cells["series"].unique())
    out = np.zeros((len(names), steps))
    row = cells["series"].map({n: i for i, n in enumerate(names)}).to_numpy()
    out[row, cells["step"].to_numpy()] = cells[column].to_numpy(dtype=float)
    return out


def build_panel(cells: pd.DataFrame, grain: str) -> Panel:
    """cells: day (YYYY-MM-DD), hour, series and the raw measure columns of the grain."""
    spec = GRAINS[grain]
    days = pd.to_datetime(cells["day"]).dt.date
    start = min(days)
    hours = cells["hour"].clip(lower=0).to_numpy() if spec.per_day == 24 else 0
    step = np.array([(d - start).days for d in days]) * spec.per_day + hours
    cells = (
        cells.assign(step=step).groupby(["series", "step"], as_index=False).sum(numeric_only=True)
    )
    steps = int(cells["step"].max()) + 1
    names = tuple(sorted(cells["series"].unique()))
    values = measures(cells, grain, start, steps)
    if spec.total:
        names += (ALL,)
        values = {m: np.vstack([v, v.sum(axis=0)]) for m, v in values.items()}
    return Panel(grain, spec.per_day, start, names, values)


def measures(cells: pd.DataFrame, grain: str, start: date, steps: int) -> dict[str, Values]:
    per_day = GRAINS[grain].per_day
    count = grid(cells, "rows", start, steps, per_day)
    if grain == "hour_level":
        return {"lines": count}
    if grain == "element_day":
        return {"value": grid(cells, "value", start, steps, per_day)}
    if grain == "day":
        out = {"count": count}
        if cells["amount"].notna().any():
            out["amount"] = grid(cells.fillna({"amount": 0.0}), "amount", start, steps, per_day)
        return out
    out = {"rides": count}
    if cells["distance"].notna().any():
        distance = grid(cells.fillna({"distance": 0.0}), "distance", start, steps, per_day)
        seconds = grid(cells.fillna({"seconds": 0.0}), "seconds", start, steps, per_day)
        with np.errstate(divide="ignore", invalid="ignore"):
            out["speed"] = np.where(seconds > 0, distance * 3600.0 / seconds, np.nan)
    return out


def steady_series(cells: pd.DataFrame, presence: float, negative: float) -> list[str]:
    """steady_series are the readings kept on most days and seldom below zero.

    The forecast fills a missing day with zero and never forecasts below it, so a sparse or often
    negative reading would read as wrong.
    """
    days = cells["day"].nunique()
    out = []
    for name, one in cells.groupby("series"):
        values = one["value"].dropna()
        if days and len(values) >= presence * days and (values < 0).mean() <= negative:
            out.append(str(name))
    return sorted(out)


def top_share(totals: dict[str, float], share: float) -> list[str]:
    ranked = sorted(totals.items(), key=lambda kv: (-kv[1], kv[0]))
    whole, kept, out = sum(totals.values()), 0.0, []
    for name, value in ranked:
        if whole > 0 and kept >= share * whole:
            break
        out.append(name)
        kept += value
    return out
