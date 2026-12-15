from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass
from typing import Any

import numpy as np
from numpy.typing import NDArray

CHAMPION = "champion"
REJECTED = "rejected"
DRAWS = 1000
TOP_SHARE = 0.1
MIN_LIFT = 0.10
FLAT = 1e-4


@dataclass(frozen=True)
class Judgement:
    auc: float
    rule_auc: float
    gap_low: float
    lift_at_top: float
    calibration: float
    state: str
    reason: str


def count_top(scores: Sequence[float], labels: Sequence[int], share: float = TOP_SHARE) -> int:
    k = max(1, int(len(scores) * share))
    order = sorted(range(len(scores)), key=lambda i: (-scores[i], i))
    return sum(labels[i] for i in order[:k])


def lift_at_top(model: Sequence[float], rule: Sequence[float], labels: Sequence[int]) -> float:
    mine, theirs = count_top(model, labels), count_top(rule, labels)
    if not theirs:
        return 1.0 if mine else 0.0
    return mine / theirs - 1


def rank_average(values: NDArray[Any]) -> NDArray[np.float64]:
    _, inverse, counts = np.unique(values, return_inverse=True, return_counts=True)
    ends = np.cumsum(counts)
    ranks: NDArray[np.float64] = ((ends - counts + 1 + ends) / 2)[inverse]
    return ranks


def score_auc_fast(scores: NDArray[Any], labels: NDArray[Any]) -> float:
    pos = int(labels.sum())
    neg = len(labels) - pos
    if not pos or not neg:
        return 0.5
    ranks = rank_average(scores)
    return float((ranks[labels == 1].sum() - pos * (pos + 1) / 2) / (pos * neg))


def bootstrap_gap_low(
    model: Sequence[float],
    rule: Sequence[float],
    labels: Sequence[int],
    draws: int = DRAWS,
    seed: int = 7,
) -> float:
    rng = np.random.default_rng(seed)
    m, r, y = np.asarray(model, float), np.asarray(rule, float), np.asarray(labels, int)
    gaps = []
    for _ in range(draws):
        idx = rng.integers(0, len(y), len(y))
        gaps.append(score_auc_fast(m[idx], y[idx]) - score_auc_fast(r[idx], y[idx]))
    return float(np.quantile(gaps, 0.025))


def measure_calibration(chances: Sequence[float], labels: Sequence[int], bins: int = 10) -> float:
    order = sorted(range(len(chances)), key=lambda i: chances[i])
    size = max(1, len(order) // bins)
    gaps = []
    for start in range(0, len(order), size):
        part = order[start : start + size]
        predicted = sum(chances[i] for i in part) / len(part)
        observed = sum(labels[i] for i in part) / len(part)
        gaps.append(abs(predicted - observed))
    return sum(gaps) / len(gaps) if gaps else 0.0


def judge_challenger(
    model: Sequence[float], rule: Sequence[float], labels: Sequence[int], draws: int = DRAWS
) -> Judgement:
    y = np.asarray(labels, int)
    auc = score_auc_fast(np.asarray(model, float), y)
    rule_auc = score_auc_fast(np.asarray(rule, float), y)
    low = bootstrap_gap_low(model, rule, labels, draws)
    lift = lift_at_top(model, rule, labels)
    calibration = measure_calibration(model, labels)
    numbers = f"AUC {auc:.3f} vs rule {rule_auc:.3f}, gap low {low:.3f}, lift {lift:.2f}"
    if low <= 0:
        return Judgement(
            auc, rule_auc, low, lift, calibration, REJECTED, f"{numbers}: gap not above 0"
        )
    if lift < MIN_LIFT:
        return Judgement(auc, rule_auc, low, lift, calibration, REJECTED, f"{numbers}: lift < 0.10")
    return Judgement(auc, rule_auc, low, lift, calibration, CHAMPION, numbers)


def find_direction(
    predict: Callable[[list[list[float]]], Sequence[float]],
    rows: Sequence[Sequence[float]],
    column: int,
) -> str:
    values = sorted(r[column] for r in rows)
    medians = [sorted(r[j] for r in rows)[len(rows) // 2] for j in range(len(rows[0]))]
    low, high = list(medians), list(medians)
    low[column], high[column] = values[len(values) // 4], values[(3 * len(values)) // 4]
    a, b = predict([low, high])
    if abs(b - a) < FLAT:
        return "mixed"
    return "up" if b > a else "down"


def rank_drivers(
    gains: Mapping[str, float],
    features: Sequence[str],
    labels: Mapping[str, str],
    predict: Callable[[list[list[float]]], Sequence[float]],
    rows: Sequence[Sequence[float]],
    top: int = 8,
) -> list[dict[str, object]]:
    total = sum(gains.values()) or 1.0
    ranked = sorted(gains.items(), key=lambda kv: -kv[1])[:top]
    return [
        {
            "feature": name,
            "label": labels.get(name, name),
            "weight": round(gain / total, 4),
            "direction": find_direction(predict, rows, features.index(name)),
        }
        for name, gain in ranked
    ]
