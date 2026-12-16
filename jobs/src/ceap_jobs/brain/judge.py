import math
from collections.abc import Mapping, Sequence
from dataclasses import dataclass

import numpy as np

from ceap_jobs.trust.calibrate import split_bins
from ceap_jobs.trust.intervals import Interval, bootstrap_intervals
from ceap_jobs.trust.stats import TOP_SHARE, measure_gain, rank_average, score_auc_fast

CHAMPION = "champion"
REJECTED = "rejected"
DRAWS = 1000
MIN_GAIN_AT_TOP = 0.10
MIN_RHO = 0.01
MAX_CALIBRATION = 0.05


@dataclass(frozen=True)
class Judgement:
    auc: float
    rule_auc: float
    gap_low: float
    gain_at_top: float
    calibration: float
    state: str
    reason: str
    intervals: dict[str, Interval]


def count_top(scores: Sequence[float], labels: Sequence[int], share: float = TOP_SHARE) -> int:
    k = max(1, int(len(scores) * share))
    order = sorted(range(len(scores)), key=lambda i: (-scores[i], i))
    return sum(labels[i] for i in order[:k])


def gain_at_top(model: Sequence[float], rule: Sequence[float], labels: Sequence[int]) -> float:
    return measure_gain(count_top(model, labels), count_top(rule, labels))


def bootstrap_gap_low(
    model: Sequence[float],
    rule: Sequence[float],
    labels: Sequence[int],
    draws: int = DRAWS,
    seed: int = 7,
) -> float:
    return bootstrap_intervals(model, rule, labels, draws, seed)["aucGap"]["low"]


def measure_calibration(chances: Sequence[float], labels: Sequence[int], bins: int = 10) -> float:
    gaps = []
    for part in split_bins(chances, bins):
        predicted = sum(chances[i] for i in part) / len(part)
        observed = sum(labels[i] for i in part) / len(part)
        gaps.append(abs(predicted - observed))
    return sum(gaps) / len(gaps) if gaps else 0.0


def judge_challenger(
    model: Sequence[float],
    rule: Sequence[float],
    labels: Sequence[int],
    draws: int = DRAWS,
    calibrated: Sequence[float] | None = None,
) -> Judgement:
    y = np.asarray(labels, int)
    auc = score_auc_fast(np.asarray(model, float), y)
    rule_auc = score_auc_fast(np.asarray(rule, float), y)
    intervals = bootstrap_intervals(model, rule, labels, draws)
    low = intervals["aucGap"]["low"]
    gain = gain_at_top(model, rule, labels)
    calibration = measure_calibration(model if calibrated is None else calibrated, labels)
    numbers = f"AUC {auc:.3f} vs rule {rule_auc:.3f}, gap low {low:.3f}, top-10% gain {gain:.0%}"
    verdict = find_failure(low, gain, calibration)
    state = REJECTED if verdict else CHAMPION
    reason = f"{numbers}: {verdict}" if verdict else numbers
    return Judgement(auc, rule_auc, low, gain, calibration, state, reason, intervals)


def find_failure(low: float, gain: float, calibration: float) -> str:
    if low <= 0:
        return "gap not above 0"
    if gain < MIN_GAIN_AT_TOP:
        return "top-10% gain < 10%"
    if calibration > MAX_CALIBRATION:
        return f"calibration error {calibration:.3f} > {MAX_CALIBRATION}"
    return ""


def find_direction(values: Sequence[float], labels: Sequence[int]) -> str:
    pairs = [(v, y) for v, y in zip(values, labels, strict=True) if not math.isnan(v)]
    if len(pairs) < 2:
        return "mixed"
    x = rank_average(np.asarray([v for v, _ in pairs], float))
    y = np.asarray([lab for _, lab in pairs], float)
    if x.std() == 0 or y.std() == 0:
        return "mixed"
    rho = float(np.corrcoef(x, y)[0, 1])
    if abs(rho) < MIN_RHO:
        return "mixed"
    return "up" if rho > 0 else "down"


def rank_drivers(
    gains: Mapping[str, float],
    features: Sequence[str],
    names: Mapping[str, str],
    rows: Sequence[Sequence[float]],
    outcomes: Sequence[int],
    top: int = 8,
) -> list[dict[str, object]]:
    total = sum(gains.values()) or 1.0
    ranked = sorted(gains.items(), key=lambda kv: -kv[1])[:top]
    return [
        {
            "feature": name,
            "label": names.get(name, name),
            "weight": round(gain / total, 4),
            "direction": find_direction([r[features.index(name)] for r in rows], outcomes),
        }
        for name, gain in ranked
    ]
