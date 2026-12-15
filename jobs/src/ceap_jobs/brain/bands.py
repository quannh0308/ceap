import bisect
from collections.abc import Callable, Sequence
from typing import Any

MAX_BANDS = 10
UNDELIVERED = 1000.0
NOT_DELIVERED = UNDELIVERED - 100
REPURCHASE_BASE = 1e6
Band = dict[str, Any]


def find_lows(rules: Sequence[float], count: int, cap: float) -> list[float]:
    below = sorted(v for v in rules if v < cap)
    above = [v for v in rules if v >= cap]
    n = len(below)
    lows = {below[(i * n) // count] for i in range(count)} if n else set()
    return sorted(lows | ({min(above)} if above else set()))


def locate_band(lows: Sequence[float], value: float) -> int:
    return max(0, bisect.bisect_right(lows, value) - 1)


def label_band(outcome: str, low: float, high: float) -> str:
    if outcome == "low-score-risk":
        if low >= NOT_DELIVERED:
            return "not delivered when reviewed"
        return f"delivered in {low:.0f} to {high:.0f} days"
    if outcome == "review-writer":
        if low == high:
            return f"{low:.0f} earlier written reviews"
        return f"{low:.0f} to {high:.0f} earlier written reviews"
    if outcome.startswith("goal-"):
        return f"{low:.0f} to {high:.0f} earlier orders"
    if high <= 0:
        return "first order"
    recent = max(0.0, (REPURCHASE_BASE - high) / 1000)
    oldest = max(recent, (REPURCHASE_BASE - low) / 1000)
    return f"ordered before, last {recent:.0f} to {oldest:.0f} days earlier"


def build_bands(
    outcome: str, rules: Sequence[float], labels: Sequence[int], count: int = MAX_BANDS
) -> list[Band]:
    cap = NOT_DELIVERED if outcome == "low-score-risk" else 1.0
    lows = find_lows(rules, count, cap)
    seen = [0] * len(lows)
    hits = [0] * len(lows)
    tops = list(lows)
    for v, y in zip(rules, labels, strict=True):
        i = locate_band(lows, v)
        seen[i], hits[i], tops[i] = seen[i] + 1, hits[i] + y, max(tops[i], v)
    return [
        {
            "label": label_band(outcome, low, tops[i]),
            "low": round(low, 4),
            "high": round(tops[i], 4),
            "examples": seen[i],
            "rate": round(hits[i] / seen[i], 4),
        }
        for i, low in enumerate(lows)
        if seen[i]
    ]


def predict_by_band(bands: Sequence[Band]) -> Callable[[Sequence[float]], list[float]]:
    lows = [float(b["low"]) for b in bands]
    rates = [float(b["rate"]) for b in bands]

    def predict(rules: Sequence[float]) -> list[float]:
        return [rates[locate_band(lows, float(v))] for v in rules]

    return predict


def chance_per_person(people: Sequence[str], chances: Sequence[float]) -> dict[str, float]:
    misses: dict[str, float] = {}
    for person, p in zip(people, chances, strict=True):
        misses[person] = misses.get(person, 1.0) * (1.0 - min(max(p, 0.0), 1.0))
    return {person: 1.0 - miss for person, miss in misses.items()}
