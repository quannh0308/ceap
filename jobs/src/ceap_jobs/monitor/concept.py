from collections.abc import Sequence
from typing import Any

import numpy as np
from numpy.typing import NDArray

from ceap_jobs.trust.stats import count_top_fast, measure_gain, score_auc_fast

DRAWS = 1000
SEED = 7
MIN_LABELS = 200
MIN_POSITIVES = 20
MAX_CALIBRATION = 0.05
BINS = 10


def calibration_fast(chances: NDArray[np.float64], labels: NDArray[np.int64]) -> float:
    if not len(chances):
        return 0.0
    order = np.argsort(chances, kind="stable")
    parts = np.array_split(order, min(BINS, len(order)))
    gaps = [abs(chances[p].mean() - labels[p].mean()) for p in parts if len(p)]
    return float(np.mean(gaps))


def measure(
    chances: Sequence[float], rule: Sequence[float], labels: Sequence[int]
) -> dict[str, float]:
    m, r, y = np.asarray(chances, float), np.asarray(rule, float), np.asarray(labels, np.int64)
    gain = measure_gain(count_top_fast(m, y), count_top_fast(r, y))
    return {
        "records": len(y),
        "positives": int(y.sum()),
        "auc": round(score_auc_fast(m, y), 4),
        "gainOverRule": round(gain, 4),
        "calibration": round(calibration_fast(m, y), 4),
    }


def enough(labels: Sequence[int]) -> bool:
    return len(labels) >= MIN_LABELS and sum(labels) >= MIN_POSITIVES


def bound(values: list[float]) -> dict[str, float]:
    return {
        "low": round(float(np.quantile(values, 0.025)), 4),
        "high": round(float(np.quantile(values, 0.975)), 4),
    }


def judge_concept(
    test: tuple[Sequence[float], Sequence[float], Sequence[int]],
    new: tuple[Sequence[float], Sequence[float], Sequence[int]],
    draws: int = DRAWS,
) -> dict[str, Any]:
    if not enough(new[2]):
        need = f"need {MIN_LABELS} and {MIN_POSITIVES}"
        reason = f"{len(new[2])} new labels, {sum(new[2])} positive; {need}"
        return {"state": "not_measured", "reason": reason, "newLabels": len(new[2])}
    if not enough(test[2]):
        return {"state": "not_measured", "reason": "the test set is too small to compare"}
    tm, ty = np.asarray(test[0], float), np.asarray(test[2], np.int64)
    nm, ny = np.asarray(new[0], float), np.asarray(new[2], np.int64)
    rng = np.random.default_rng(SEED)
    gaps, calibrations = [], []
    for _ in range(draws):
        a, b = rng.integers(0, len(ty), len(ty)), rng.integers(0, len(ny), len(ny))
        gaps.append(score_auc_fast(nm[b], ny[b]) - score_auc_fast(tm[a], ty[a]))
        calibrations.append(calibration_fast(nm[b], ny[b]))
    gap, calibration = bound(gaps), bound(calibrations)
    drifted = gap["high"] < 0 or calibration["low"] > MAX_CALIBRATION
    return {
        "state": "drifted" if drifted else "stable",
        "test": measure(*test),
        "new": measure(*new),
        "aucGap": gap,
        "calibration": calibration,
        "draws": draws,
    }


def compare_shadow(
    champion: Sequence[float], challenger: Sequence[float], labels: Sequence[int], draws: int = 200
) -> dict[str, Any]:
    c, h, y = (
        np.asarray(champion, float),
        np.asarray(challenger, float),
        np.asarray(labels, np.int64),
    )
    rng = np.random.default_rng(SEED)
    aucs: dict[str, list[float]] = {"champion": [], "challenger": [], "gap": []}
    for _ in range(draws):
        i = rng.integers(0, len(y), len(y))
        aucs["champion"].append(score_auc_fast(c[i], y[i]))
        aucs["challenger"].append(score_auc_fast(h[i], y[i]))
        aucs["gap"].append(aucs["challenger"][-1] - aucs["champion"][-1])
    gain = measure_gain(count_top_fast(h, y), count_top_fast(c, y))
    return {
        "records": len(y),
        "positives": int(y.sum()),
        "champion": {"auc": round(score_auc_fast(c, y), 4), "interval": bound(aucs["champion"])},
        "challenger": {
            "auc": round(score_auc_fast(h, y), 4),
            "interval": bound(aucs["challenger"]),
        },
        "challengerGainAtTop": round(gain, 4),
        "championCalibration": round(calibration_fast(c, y), 4),
        "challengerCalibration": round(calibration_fast(h, y), 4),
        "gap": bound(aucs["gap"]),
        "championGainOverChallenger": round(
            measure_gain(count_top_fast(c, y), count_top_fast(h, y)), 4
        ),
    }
