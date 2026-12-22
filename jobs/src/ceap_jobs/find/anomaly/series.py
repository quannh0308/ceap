from dataclasses import dataclass

import numpy as np
import pandas as pd
from statsmodels.tsa.seasonal import STL

PERIOD = 7
SEASON_SMOOTH = 35
TREND_SMOOTH = 57
MIN_POINTS = 4 * PERIOD
Z_FLAG = 4.0
MAD_SCALE = 1.4826
VOLUME_SHARE = 0.95
SPIKES = 50
SPIKE_LOW, SPIKE_HIGH = 1.5, 3.0
RECALL_BAR = 0.8
MONTH_BUDGET = 20
SEED = 48
MIN_MONTH_DAYS = 3
MONTH_END = 99
LEVEL_DAYS = 31
MIN_FACTOR = 0.05
TINY = 1e-9
ZERO_SHARE = 0.5
TAIL = 0.999
FALLS = "falls"
COVERAGE = 0.5
RAREST = 0.002
SENTINELS = (9999.0, 99999.0, 999999.0, 32767.0, 65535.0)


@dataclass(frozen=True)
class Fit:
    expected: "np.ndarray[tuple[int], np.dtype[np.float64]]"
    z: "np.ndarray[tuple[int], np.dtype[np.float64]]"
    mad: float


@dataclass(frozen=True)
class Scan:
    flags: pd.DataFrame
    eligible: int
    sparse: int
    mads: dict[tuple[str, int], float]


def pick_entities(totals: "pd.Series[float]", share: float = VOLUME_SHARE) -> list[str]:
    ordered = totals[totals > 0].sort_values(ascending=False, kind="stable")
    if ordered.empty:
        return []
    covered = ordered.cumsum() / ordered.sum()
    keep = int((covered < share).sum()) + 1
    return [str(k) for k in ordered.index[:keep]]


def fill_days(points: pd.DataFrame, days: "pd.Index[str]") -> "pd.Series[float]":
    values = points.groupby("day")["value"].sum()
    return values.reindex(days, fill_value=0.0).astype("float64")


def score_resid(
    values: "np.ndarray[tuple[int], np.dtype[np.float64]]",
    resid: "np.ndarray[tuple[int], np.dtype[np.float64]]",
) -> Fit | None:
    middle = float(np.median(resid))
    mad = float(np.median(np.abs(resid - middle)))
    if mad <= TINY * (1.0 + float(np.mean(np.abs(values)))):
        return None
    return Fit(values - resid, (resid - middle) / (MAD_SCALE * mad), mad)


def decompose(values: "np.ndarray[tuple[int], np.dtype[np.float64]]", robust: bool) -> Fit | None:
    stl = STL(values, period=PERIOD, seasonal=SEASON_SMOOTH, trend=TREND_SMOOTH, robust=robust)
    return score_resid(values, np.asarray(stl.fit().resid, dtype="float64"))


def month_days(
    days: "pd.Index[str] | None", size: int
) -> "np.ndarray[tuple[int], np.dtype[np.int64]]":
    if days is None or len(days) != size:
        return np.zeros(size, dtype="int64")
    at = pd.to_datetime(pd.Series(days, dtype="object"), errors="coerce")
    day = at.dt.day.fillna(0).astype("int64").to_numpy()
    return np.where(at.dt.is_month_end.fillna(False).to_numpy(), MONTH_END, day)


def month_factors(
    values: "np.ndarray[tuple[int], np.dtype[np.float64]]",
    keys: "np.ndarray[tuple[int], np.dtype[np.int64]]",
) -> "np.ndarray[tuple[int], np.dtype[np.float64]]":
    level = pd.Series(values).rolling(LEVEL_DAYS, center=True, min_periods=1).median().to_numpy()
    out = np.ones(len(values))
    for key in np.unique(keys[keys > 0]):
        at = (keys == key) & (level > TINY)
        ratio = float(np.median(values[at] / level[at])) if int(at.sum()) >= MIN_MONTH_DAYS else 1.0
        if ratio >= MIN_FACTOR:
            out[keys == key] = ratio
    return out


def fit_series(
    values: "np.ndarray[tuple[int], np.dtype[np.float64]]", days: "pd.Index[str] | None" = None
) -> Fit | None:
    if len(values) < MIN_POINTS:
        return None
    factors = month_factors(values, month_days(days, len(values)))
    adjusted = values / factors
    rough = decompose(adjusted, robust=True)
    if rough is None:
        return None
    cleaned = np.where(np.abs(rough.z) > Z_FLAG, rough.expected, adjusted)
    fit = decompose(cleaned, robust=False)
    if fit is None:
        return None
    expected = fit.expected * factors
    scored = score_resid(adjusted, adjusted - fit.expected)
    if scored is None:
        return None
    return Fit(expected, scored.z, scored.mad)


def threshold(mad: float) -> float:
    return Z_FLAG * MAD_SCALE * mad


RESULT_COLUMNS = ("entity", "hour", "day", "value", "expected", "score", "mad", "row")
RESULT_SCHEMA = (
    "entity string, hour int, day string, value double, expected double, "
    "score double, mad double, row string"
)


def plain(frame: pd.DataFrame) -> pd.DataFrame:
    texts = {c: object for c in ("entity", "day", "row")}
    numbers = {c: "float64" for c in ("value", "expected", "score", "mad")}
    return frame.astype({**texts, **numbers, "hour": "int64"})


def scan_tail(entity: str, hour: int, values: "pd.Series[float]") -> pd.DataFrame:
    """scan_tail flags the rarest 1 in 1,000 days of a reading that is zero on most days,
    against its usual value on a day it is not zero."""
    falls = values[values > 0]
    cut = float(values.quantile(TAIL))
    usual = float(falls.median())
    spread = float((falls - usual).abs().median()) * MAD_SCALE or 1.0
    hit = (values > cut) & (values > usual)
    flags = pd.DataFrame(
        {
            "entity": entity,
            "hour": hour,
            "day": values.index[hit.to_numpy()],
            "value": values[hit].to_numpy(),
            "expected": usual,
            "score": (values[hit].to_numpy() - usual) / spread,
            "row": FALLS,
        }
    )
    stat = pd.DataFrame([{"entity": entity, "hour": hour, "row": "tail"}])
    out = pd.concat([flags, stat], ignore_index=True).reindex(columns=list(RESULT_COLUMNS))
    return plain(out)


def mostly_zero(values: "pd.Series[float]") -> bool:
    zeros = float((values == 0).mean())
    return len(values) >= MIN_POINTS and zeros >= ZERO_SHARE and bool((values > 0).any())


def sparse_row(entity: str, hour: int) -> pd.DataFrame:
    return plain(
        pd.DataFrame([{"entity": entity, "hour": hour, "row": "sparse"}], columns=RESULT_COLUMNS)
    )


def readings(group: pd.DataFrame, days: "pd.Index[str]") -> "pd.Series[float] | None":
    """readings are a series on the days it was read: a day with no reading is missing,
    not zero, and a sentinel code such as 9999 is no reading. None when the series
    covers under half of its span."""
    read = group.groupby("day")["value"].mean()
    read = read[~read.abs().isin(SENTINELS)]
    at = days.get_indexer(read.index)
    if len(read) < MIN_POINTS or (at < 0).any():
        return None
    span = days[int(at.min()) : int(at.max()) + 1]
    return read.reindex(span) if len(read) >= COVERAGE * len(span) else None


def rarest_bar(z: "np.ndarray[tuple[int], np.dtype[np.float64]]") -> float:
    """rarest_bar is the score a reading day needs to be among the series' rarest 1 in 500
    days, so a heavy-tailed series flags only its rarest days, not every windy one."""
    return float(np.quantile(np.abs(z), 1 - RAREST))


def scan_group(group: pd.DataFrame, days: "pd.Index[str]", tail: bool = False) -> pd.DataFrame:
    entity, hour = str(group["entity"].iloc[0]), int(group["hour"].iloc[0])
    values = fill_days(group, days)
    if tail:
        read = readings(group, days)
        if read is None:
            return sparse_row(entity, hour)
        if mostly_zero(read.dropna()):
            return scan_tail(entity, hour, read.dropna())
        values, days = read.fillna(float(read.median())), pd.Index(read.index)
    fit = fit_series(values.to_numpy(), days)
    if fit is None:
        return sparse_row(entity, hour)
    hit = np.abs(fit.z) > Z_FLAG
    if tail:
        hit &= np.abs(fit.z) >= rarest_bar(fit.z)
    flags = pd.DataFrame(
        {
            "entity": entity,
            "hour": hour,
            "day": days[hit],
            "value": values.to_numpy()[hit],
            "expected": fit.expected[hit],
            "score": fit.z[hit],
            "row": "flag",
        }
    )
    stat = pd.DataFrame([{"entity": entity, "hour": hour, "mad": fit.mad, "row": "fit"}])
    out = pd.concat([flags, stat], ignore_index=True).reindex(columns=list(RESULT_COLUMNS))
    return plain(out)


def summarize(results: pd.DataFrame) -> Scan:
    fits = results[results["row"] == "fit"]
    mads = {(str(r["entity"]), int(r["hour"])): float(r["mad"]) for r in fits.to_dict("records")}
    flags = results[results["row"].isin(["flag", FALLS])].reset_index(drop=True)
    sparse = int((results["row"] == "sparse").sum())
    tails = int((results["row"] == "tail").sum())
    return Scan(flags[list(FLAG_COLUMNS)], len(mads) + tails, sparse, mads)


FLAG_COLUMNS = ("entity", "hour", "day", "value", "expected", "score", "row")


def scan_series(points: pd.DataFrame) -> Scan:
    days = pd.Index(sorted(points["day"].unique()))
    entities = pick_entities(points.groupby("entity")["value"].sum())
    chosen = points[points["entity"].isin(entities)]
    parts = [scan_group(g, days) for _, g in chosen.groupby(["entity", "hour"], sort=True)]
    results = pd.concat(parts, ignore_index=True) if parts else pd.DataFrame(columns=RESULT_COLUMNS)
    return summarize(results)


def inject_one(
    values: "np.ndarray[tuple[int], np.dtype[np.float64]]",
    at: int,
    size: float,
    days: "pd.Index[str] | None" = None,
) -> bool:
    spiked = values.copy()
    spiked[at] += size * month_factors(values, month_days(days, len(values)))[at]
    fit = fit_series(spiked, days)
    return fit is not None and abs(float(fit.z[at])) > Z_FLAG


Spike = tuple[tuple[str, int], int, float]


def plan_spikes(mads: dict[tuple[str, int], float], days: int, seed: int = SEED) -> list[Spike]:
    rng = np.random.default_rng(seed)
    keys = sorted(mads)
    if not keys or days == 0:
        return []
    plan: list[Spike] = []
    for _ in range(SPIKES):
        key = keys[int(rng.integers(0, len(keys)))]
        size = float(rng.uniform(SPIKE_LOW, SPIKE_HIGH)) * threshold(mads[key])
        plan.append((key, int(rng.integers(0, days)), size))
    return plan


def spike_recall(points: pd.DataFrame, plan: list[Spike], days: "pd.Index[str]") -> float:
    if not plan:
        return 0.0
    groups = {(str(e), int(h)): g for (e, h), g in points.groupby(["entity", "hour"])}
    found = 0
    for key, at, size in plan:
        found += inject_one(fill_days(groups[key], days).to_numpy(), at, size, days)
    return found / len(plan)


def keep_budget(flags: pd.DataFrame, month: "pd.Series[str]") -> pd.DataFrame:
    if flags.empty:
        return flags
    ranked = flags.assign(_month=month.to_numpy(), _size=flags["score"].abs())
    ranked = ranked.sort_values(
        ["_month", "_size", "entity", "hour"], ascending=[True, False, True, True]
    )
    return ranked.groupby("_month", sort=False).head(MONTH_BUDGET).drop(columns=["_month", "_size"])


def series_name(entity: str, hour: int) -> str:
    name = entity or "all"
    return f"{name} at {hour}" if hour >= 0 else name
