import warnings
from collections.abc import Callable, Sequence
from dataclasses import dataclass, field
from datetime import timedelta
from typing import Any

import numpy as np
import pandas as pd
from numpy.typing import NDArray

from ceap_jobs.find.common import Judge
from ceap_jobs.find.forecast.holidays import holidays_between
from ceap_jobs.find.forecast.panel import GRAINS, Panel, Values

Steps = NDArray[np.int64]
Predictor = Callable[[Values], Values]
Trainer = Callable[[Values, Values, Values, Sequence[str]], Predictor]

FOLDS = 8
BAR = 0.10
MIN_WEEKS = 8
MODEL_WEEKS = 20
MAX_LAG_DAYS = 28
PEAK_DAYS = 56
MAX_TRAIN_ROWS = 800_000
RATES = ("speed",)
JUDGE = "wape_gain"
BASELINE_ONLY = "baseline_only"
NAMES = ("series", "hour", "weekday", "month", "holiday", "lag_a", "lag_b", "lag_c", "level")
TYPES = ("c", "q", "q", "q", "q", "q", "q", "q", "q")
PARAMS = {
    "objective": "reg:squarederror",
    "eta": 0.1,
    "max_depth": 6,
    "min_child_weight": 5,
    "subsample": 0.8,
    "colsample_bytree": 0.9,
    "tree_method": "hist",
    "seed": 7,
    "nthread": 4,
}
ROUNDS = 200


@dataclass(frozen=True)
class Band:
    name: str
    first: int
    last: int
    lags: tuple[int, int, int]
    mean: tuple[int, ...]
    baseline: int
    calendar: bool = True
    holidays: bool = True


BANDS_DEFAULT = Band("1-7", 1, 7, (7, 14, 28), (7, 14, 21, 28), baseline=7)
BANDS = (
    BANDS_DEFAULT,
    Band("8-14", 8, 14, (14, 21, 28), (14, 21, 28), baseline=14),
)


class Booster:
    """Booster is a trained band model that predicts and can be saved and loaded again."""

    def __init__(self, booster: Any, types: Sequence[str]) -> None:
        self.booster, self.types = booster, list(types)

    def __call__(self, rows: Values) -> Values:
        import xgboost

        matrix = xgboost.DMatrix(rows, feature_types=self.types, enable_categorical=True)
        return np.asarray(self.booster.predict(matrix), dtype=float)

    def save(self) -> bytes:
        return bytes(self.booster.save_raw("json"))


def load_booster(raw: bytes, types: Sequence[str] = TYPES) -> Booster:
    import xgboost

    booster = xgboost.Booster()
    booster.load_model(bytearray(raw))
    return Booster(booster, types)


def train_xgboost(x: Values, y: Values, w: Values, types: Sequence[str]) -> Predictor:
    import xgboost

    data = xgboost.DMatrix(x, label=y, weight=w, feature_types=list(types), enable_categorical=True)
    return Booster(xgboost.train(PARAMS, data, ROUNDS), types)


def targets(origin: int, band: Band, per_day: int) -> Steps:
    return np.arange(origin + (band.first - 1) * per_day + 1, origin + band.last * per_day + 1)


def read_back(history: Values, steps: Steps) -> Values:
    """Reads history columns; refuses any step after the origin, the last history column."""
    if steps.size and (steps.min() < 0 or steps.max() >= history.shape[1]):
        raise ValueError("a feature reads outside the history known at the origin")
    return history[:, steps]


def calendar(panel: Panel, steps: Steps, band: Band = BANDS_DEFAULT) -> Values:
    hours = steps * (24 // panel.per_day)
    when = pd.Timestamp(panel.start) + pd.to_timedelta(hours, unit="h")
    days = when.normalize().date
    first, last = panel.start, panel.start + timedelta(days=int(hours.max()) // 24 + 1)
    off = holidays_between(first, last) if band.holidays else set()
    cal = np.vstack([when.hour, when.weekday, when.month, [float(d in off) for d in days]])
    if not band.calendar:
        cal[:3] = 0.0
    return cal.astype(float)


def features(
    panel: Panel, measure: str, history: Values, steps: Steps, band: Band
) -> tuple[Values, Values]:
    """Rows are series-major over steps; every value read is in history, so before the origin."""
    p = panel.per_day
    lags = [read_back(history, steps - d * p) for d in band.lags]
    with warnings.catch_warnings():
        warnings.simplefilter("ignore", RuntimeWarning)
        mean = np.nanmean(np.stack([read_back(history, steps - d * p) for d in band.mean]), axis=0)
    scale = mean if measure in RATES else np.maximum(np.nan_to_num(mean), 1.0)
    scale = np.where(scale > 0, scale, np.nan)
    s, k = history.shape[0], steps.size
    cal = calendar(panel, steps, band)
    cols = [np.repeat(np.arange(s, dtype=float), k)]
    cols += [np.tile(c, s) for c in cal]
    cols += [(lag / scale).ravel() for lag in lags]
    cols += [np.log1p(scale).ravel()]
    return np.column_stack(cols), scale.ravel()


def fit(panel: Panel, measure: str, history: Values, band: Band, train: Trainer) -> Predictor:
    origin = history.shape[1] - 1
    s, p = history.shape[0], panel.per_day
    window = max(PEAK_DAYS * p, MAX_TRAIN_ROWS // s)
    steps = np.arange(max(MAX_LAG_DAYS * p, origin - window + 1), origin + 1)
    x, scale = features(panel, measure, history, steps, band)
    y = history[:, steps].ravel()
    keep = np.isfinite(y) & np.isfinite(scale)
    return train(x[keep], y[keep] / scale[keep], scale[keep], TYPES)


def predict(
    panel: Panel, measure: str, history: Values, band: Band, model: Predictor, steps: Steps
) -> Values:
    x, scale = features(panel, measure, history, steps, band)
    out = np.maximum(model(x), 0.0) * scale
    return out.reshape(history.shape[0], steps.size)


def baseline(panel: Panel, history: Values, band: Band, steps: Steps) -> Values:
    return read_back(history, steps - band.baseline * panel.per_day)


@dataclass
class Folds:
    actual: list[Values] = field(default_factory=list)
    model: list[Values] = field(default_factory=list)
    base: list[Values] = field(default_factory=list)


def wape(actual: Values, guess: Values, mask: NDArray[np.bool_]) -> float:
    whole = float(np.abs(actual[mask]).sum())
    return float(np.abs(actual[mask] - guess[mask]).sum()) / whole if whole > 0 else 0.0


def gain(folds: Folds) -> float:
    a, m, b = (np.hstack(x) for x in (folds.actual, folds.model, folds.base))
    mask = np.isfinite(a) & np.isfinite(m) & np.isfinite(b)
    base = wape(a, b, mask)
    return 1.0 - wape(a, m, mask) / base if base > 0 else 0.0


def backtest(panel: Panel, measure: str, band: Band, train: Trainer | None) -> Folds:
    values, p = panel.values[measure], panel.per_day
    end, folds = panel.steps - 1, Folds()
    for f in range(1, FOLDS + 1):
        origin = end - 7 * p * f
        steps = targets(origin, band, p)
        steps = steps[steps <= end]
        if not steps.size or origin - band.baseline * p < 0:
            continue
        history = values[:, : origin + 1]
        base = baseline(panel, history, band, steps)
        model = base
        if train is not None:
            model = predict(
                panel, measure, history, band, fit(panel, measure, history, band, train), steps
            )
        folds.actual.append(values[:, steps])
        folds.model.append(model)
        folds.base.append(base)
    return folds


def interval(folds: Folds, shown: str) -> tuple[Values, Values]:
    a = np.hstack(folds.actual)
    guess = np.hstack(folds.model if shown == "xgboost" else folds.base)
    err = np.where(np.isfinite(a) & np.isfinite(guess), a - guess, np.nan)
    with warnings.catch_warnings():
        warnings.simplefilter("ignore", RuntimeWarning)
        low, high = np.nanpercentile(err, [10, 90], axis=1)
    return np.nan_to_num(low), np.nan_to_num(high)


@dataclass(frozen=True)
class Shown:
    measure: str
    band: Band
    method: str
    steps: Steps
    value: Values
    base: Values
    low: Values
    high: Values
    gain: float


def forecast_band(
    panel: Panel, measure: str, band: Band, train: Trainer | None, passed: bool, folds: Folds
) -> Shown:
    values = panel.values[measure]
    origin = panel.steps - 1
    steps = targets(origin, band, panel.per_day)
    base = baseline(panel, values, band, steps)
    value, method = base, "baseline"
    if passed and train is not None:
        model = fit(panel, measure, values, band, train)
        value, method = predict(panel, measure, values, band, model, steps), "xgboost"
    low, high = interval(folds, method)
    return Shown(
        measure,
        band,
        method,
        steps,
        value,
        base,
        np.maximum(value + low[:, None], 0.0),
        np.maximum(value + high[:, None], 0.0),
        gain(folds),
    )


def forecast_measure(panel: Panel, measure: str, train: Trainer | None) -> list[Shown]:
    folds = {b.name: backtest(panel, measure, b, train) for b in BANDS}
    gains = [gain(folds[b.name]) for b in BANDS]
    passed = train is not None and min(gains) >= BAR
    return [forecast_band(panel, measure, b, train, passed, folds[b.name]) for b in BANDS]


def peaks(panel: Panel, shown: list[Shown]) -> dict[str, NDArray[np.bool_]]:
    if not GRAINS[panel.grain].peaks or "speed" not in panel.values:
        return {}
    recent = slice(panel.steps - PEAK_DAYS * panel.per_day, panel.steps)
    with warnings.catch_warnings():
        warnings.simplefilter("ignore", RuntimeWarning)
        busy = np.nanpercentile(panel.values["rides"][:, recent], 90, axis=1)
        slow = np.nanpercentile(panel.values["speed"][:, recent], 25, axis=1)
    by = {(s.measure, s.band.name): s.value for s in shown}
    out = {}
    for band in BANDS:
        rides, speed = by[("rides", band.name)], by[("speed", band.name)]
        with np.errstate(invalid="ignore"):
            out[band.name] = (rides >= busy[:, None]) & (speed <= slow[:, None])
    return out


def to_rows(panel: Panel, shown: list[Shown]) -> pd.DataFrame:
    marks = peaks(panel, shown)
    origin = panel.time(panel.steps - 1)
    frames = []
    for s in shown:
        n, k = len(panel.series), s.steps.size
        at = [panel.time(int(t)) for t in s.steps]
        peak = marks.get(s.band.name, np.zeros((n, k), dtype=bool))
        frames.append(
            pd.DataFrame(
                {
                    "measure": s.measure,
                    "series": np.repeat(panel.series, k),
                    "grain": panel.grain,
                    "method": s.method,
                    "band": s.band.name,
                    "origin": origin,
                    "at": np.tile(np.array(at, dtype="datetime64[us]"), n),
                    "value": s.value.ravel(),
                    "low": s.low.ravel(),
                    "high": s.high.ravel(),
                    "baseline": s.base.ravel(),
                    "peak": peak.ravel(),
                }
            )
        )
    rows = pd.concat(frames, ignore_index=True)
    kept: pd.DataFrame = rows.loc[np.isfinite(rows["value"])].reset_index(drop=True)
    return kept


@dataclass(frozen=True)
class Outcome:
    rows: pd.DataFrame
    judge: Judge
    gains: dict[str, dict[str, float]]
    methods: dict[str, str]


def forecast(panel: Panel, train: Trainer) -> Outcome:
    model_ok = panel.weeks >= MODEL_WEEKS
    shown = [
        s for m in panel.values for s in forecast_measure(panel, m, train if model_ok else None)
    ]
    gains = {m: {s.band.name: s.gain for s in shown if s.measure == m} for m in panel.values}
    methods = {s.measure: s.method for s in shown}
    main = next(iter(panel.values))
    if not model_ok:
        judge = Judge(BASELINE_ONLY, 0.0, BAR, False)
    else:
        judge = Judge.at_least(JUDGE, min(gains[main].values()), BAR)
    return Outcome(to_rows(panel, shown), judge, gains, methods)
