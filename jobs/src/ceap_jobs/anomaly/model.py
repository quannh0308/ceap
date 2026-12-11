import math
from dataclasses import dataclass, field
from typing import Any

import pandas as pd
from sklearn.ensemble import IsolationForest  # type: ignore[import-untyped]

NUMERIC_TYPES = ("tinyint", "smallint", "int", "bigint", "float", "double", "decimal")
STRING_TYPES = ("string", "varchar", "char")
CODE_MAX_SHARE = 0.5
USUAL_LOW = 0.05
USUAL_HIGH = 0.95
RARE_SHARE = 0.001
TREES = 100
MAX_REASONS = 2
MASK = "(personal data)"


@dataclass(frozen=True)
class Roles:
    entity_key: list[str] = field(default_factory=list)
    time_column: str | None = None
    personal: list[str] = field(default_factory=list)


@dataclass(frozen=True)
class Features:
    numeric: list[str]
    codes: list[str]

    @property
    def names(self) -> list[str]:
        return [*self.numeric, *self.codes]


@dataclass(frozen=True)
class Usual:
    low: dict[str, float]
    high: dict[str, float]
    medians: dict[str, float]


@dataclass(frozen=True)
class Fitted:
    forest: Any
    features: Features
    usual: Usual


def is_type(kind: str, prefixes: tuple[str, ...]) -> bool:
    return kind.split("(")[0] in prefixes


def choose_features(
    dtypes: list[tuple[str, str]], distinct: dict[str, int], rows: int, roles: Roles
) -> Features:
    skip = {*roles.personal, *roles.entity_key, roles.time_column or ""}
    usable = [(n, k) for n, k in dtypes if n not in skip and not n.startswith("_")]
    numeric = [n for n, k in usable if is_type(k, NUMERIC_TYPES)]
    limit = max(2, int(rows * CODE_MAX_SHARE))
    codes = [n for n, k in usable if is_type(k, STRING_TYPES) and 2 <= distinct.get(n, 0) <= limit]
    return Features(numeric, codes)


def fill_missing(frame: pd.DataFrame, medians: dict[str, float]) -> pd.DataFrame:
    return frame.astype("float64").fillna(medians).fillna(0.0)


def fit_forest(sample: pd.DataFrame, features: Features, seed: int) -> Fitted:
    frame = sample[features.names].astype("float64")
    medians = {str(c): float(v) for c, v in frame.median().fillna(0.0).items()}
    forest = IsolationForest(n_estimators=TREES, random_state=seed)
    forest.fit(fill_missing(frame, medians).to_numpy())
    low = {c: float(frame[c].quantile(USUAL_LOW)) for c in features.numeric}
    high = {c: float(frame[c].quantile(USUAL_HIGH)) for c in features.numeric}
    return Fitted(forest, features, Usual(low, high, medians))


def score_frame(fitted: Fitted, frame: pd.DataFrame) -> "pd.Series[float]":
    filled = fill_missing(frame[fitted.features.names], fitted.usual.medians)
    scores = [-float(v) for v in fitted.forest.score_samples(filled.to_numpy())]
    return pd.Series(scores, index=frame.index, dtype="float64")


def format_number(value: float) -> str:
    if math.isclose(value, round(value)):
        return f"{round(value):,}"
    return f"{value:,.2f}"


def explain_number(column: str, value: float, usual: Usual) -> tuple[float, str] | None:
    low, high = usual.low[column], usual.high[column]
    spread = max(high - low, 1e-9)
    usual_text = f"the usual {format_number(low)} to {format_number(high)}"
    name = column.replace("_", " ")
    if value > high:
        return (value - high) / spread, f"{name} {format_number(value)} is far above {usual_text}"
    if value < low:
        return (low - value) / spread, f"{name} {format_number(value)} is far below {usual_text}"
    return None


def explain_code(column: str, value: str, share: float, rows: int) -> tuple[float, str] | None:
    if share > RARE_SHARE:
        return None
    seen = max(1, round(share * rows))
    name = column.replace("_", " ")
    return 1.0, f"{name} '{value}' is rare: {seen:,} of {rows:,} rows"


def explain_row(row: dict[str, Any], fitted: Fitted, rows: int) -> str:
    reasons: list[tuple[float, str]] = []
    for c in fitted.features.numeric:
        if row.get(c) is not None:
            reasons.append(explain_number(c, float(row[c]), fitted.usual) or (0.0, ""))
    for c in fitted.features.codes:
        share = float(row.get(f"_f_{c}") or 0.0)
        reasons.append(explain_code(c, str(row.get(c)), share, rows) or (0.0, ""))
    picked = [t for d, t in sorted(reasons, key=lambda r: -r[0]) if d > 0][:MAX_REASONS]
    if not picked:
        return "the mix of its values is unlike the other rows"
    return "; ".join(picked)


def build_example(row: dict[str, Any], fitted: Fitted, roles: Roles, rows: int) -> dict[str, str]:
    shown = [*roles.entity_key, roles.time_column or "", *fitted.features.names]
    out: dict[str, str] = {}
    for name in shown:
        if not name or name in out:
            continue
        if name in roles.personal:
            out[name] = MASK
        elif name in row:
            out[name] = "" if row[name] is None else str(row[name])
    out["why"] = explain_row(row, fitted, rows)
    return out
